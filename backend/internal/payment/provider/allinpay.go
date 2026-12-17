package provider

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/payment"
)

const (
	allinpayHTTPTimeout     = 15 * time.Second
	allinpayMaxResponseSize = 1 << 20
	allinpayVersion         = "12"
	allinpaySuccessCode     = "SUCCESS"
	allinpayPaidStatus      = "0000"
	allinpayPendingStatus   = "2000"
	allinpayPendingStatus2  = "2008"
	allinpayProdBaseURL     = "https://vsp.allinpay.com/apiweb"
	allinpayTestBaseURL     = "https://syb-test.allinpay.com/apiweb"
)

// Allinpay implements the RSA2-based Allinpay SYB unified payment APIs.
// Config keys: cusId, appId, orgId (optional), privateKey,
// platformPublicKey, environment (production or test), notifyUrl,
// payTypeAlipay, and payTypeWxpay.
type Allinpay struct {
	instanceID string
	config     map[string]string
	privateKey *rsa.PrivateKey
	publicKey  *rsa.PublicKey
	httpClient *http.Client
}

func NewAllinpay(instanceID string, config map[string]string) (*Allinpay, error) {
	for _, key := range []string{"cusId", "appId", "privateKey", "platformPublicKey", "notifyUrl"} {
		if strings.TrimSpace(config[key]) == "" {
			return nil, fmt.Errorf("allinpay config missing required key: %s", key)
		}
	}
	cfg := cloneStringMap(config)
	cfg["environment"] = strings.ToLower(strings.TrimSpace(cfg["environment"]))
	if cfg["environment"] == "" {
		cfg["environment"] = "production"
	}
	if cfg["environment"] != "production" && cfg["environment"] != "test" {
		return nil, fmt.Errorf("allinpay environment must be production or test")
	}
	privateKey, err := parseAllinpayPrivateKey(cfg["privateKey"])
	if err != nil {
		return nil, fmt.Errorf("allinpay merchant RSA2 private key is invalid")
	}
	publicKey, err := parseAllinpayPublicKey(cfg["platformPublicKey"])
	if err != nil {
		return nil, fmt.Errorf("allinpay platform RSA2 public key is invalid")
	}
	// The merchant portal may issue legacy 1024-bit RSA keys. Accept those,
	// but reject smaller keys as cryptographically weak.
	if privateKey.N.BitLen() < 1024 || publicKey.N.BitLen() < 1024 {
		return nil, fmt.Errorf("allinpay RSA2 keys must be at least 1024 bits")
	}
	return &Allinpay{
		instanceID: instanceID,
		config:     cfg,
		privateKey: privateKey,
		publicKey:  publicKey,
		httpClient: &http.Client{Timeout: allinpayHTTPTimeout},
	}, nil
}

func (a *Allinpay) Name() string        { return "Allinpay" }
func (a *Allinpay) ProviderKey() string { return payment.TypeAllinpay }
func (a *Allinpay) SupportedTypes() []payment.PaymentType {
	return []payment.PaymentType{payment.TypeAlipay, payment.TypeWxpay}
}

func (a *Allinpay) MerchantIdentityMetadata() map[string]string {
	if a == nil {
		return nil
	}
	return map[string]string{
		"appid":    strings.TrimSpace(a.config["appId"]),
		"cusid":    strings.TrimSpace(a.config["cusId"]),
		"currency": payment.DefaultPaymentCurrency,
	}
}

func (a *Allinpay) CreatePayment(ctx context.Context, req payment.CreatePaymentRequest) (*payment.CreatePaymentResponse, error) {
	payType := ""
	switch payment.GetBasePaymentType(req.PaymentType) {
	case payment.TypeAlipay:
		payType = strings.TrimSpace(a.config["payTypeAlipay"])
	case payment.TypeWxpay:
		payType = strings.TrimSpace(a.config["payTypeWxpay"])
	default:
		return nil, fmt.Errorf("allinpay does not support payment type %q", req.PaymentType)
	}
	if strings.TrimSpace(req.OrderID) == "" || len(req.OrderID) > 50 {
		return nil, fmt.Errorf("allinpay order number must contain 1 to 50 characters")
	}
	amount, err := payment.AmountToMinorUnit(req.Amount, payment.DefaultPaymentCurrency)
	if err != nil {
		return nil, fmt.Errorf("allinpay create payment amount: %w", err)
	}
	if amount <= 0 {
		return nil, fmt.Errorf("allinpay create payment amount must be greater than zero")
	}

	params := a.baseRequestParams()
	params["trxamt"] = strconv.FormatInt(amount, 10)
	params["reqsn"] = req.OrderID
	if payType != "" {
		params["paytype"] = payType
	}
	params["body"] = truncateUTF8(strings.TrimSpace(req.Subject), 120)
	params["notify_url"] = strings.TrimSpace(a.config["notifyUrl"])
	if returnURL := strings.TrimSpace(req.ReturnURL); returnURL != "" {
		params["front_url"] = returnURL
	}
	if clientIP := strings.TrimSpace(req.ClientIP); clientIP != "" {
		params["cusip"] = clientIP
	}

	resp, err := a.post(ctx, "/unitorder/pay", params)
	if err != nil {
		return nil, fmt.Errorf("allinpay create payment: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return nil, allinpayResponseError("create payment", resp)
	}
	payInfo := strings.TrimSpace(resp["payinfo"])
	if payInfo == "" {
		return nil, fmt.Errorf("allinpay create payment response is missing payinfo")
	}
	return &payment.CreatePaymentResponse{
		TradeNo:  strings.TrimSpace(resp["trxid"]),
		QRCode:   payInfo,
		Currency: payment.DefaultPaymentCurrency,
	}, nil
}

func (a *Allinpay) QueryOrder(ctx context.Context, orderID string) (*payment.QueryOrderResponse, error) {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return nil, fmt.Errorf("allinpay query order requires a merchant order number")
	}
	resp, err := a.query(ctx, orderID, "")
	if err != nil {
		return nil, fmt.Errorf("allinpay query order: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return nil, allinpayResponseError("query order", resp)
	}
	amount, err := parseAllinpayAmount(resp["trxamt"])
	if err != nil {
		return nil, fmt.Errorf("allinpay query order: %w", err)
	}
	return &payment.QueryOrderResponse{
		TradeNo:  strings.TrimSpace(resp["trxid"]),
		Status:   allinpayProviderStatus(resp["trxstatus"]),
		Amount:   payment.MinorUnitToAmount(amount, payment.DefaultPaymentCurrency),
		PaidAt:   parseAllinpayTime(resp["fintime"]),
		Metadata: a.MerchantIdentityMetadata(),
	}, nil
}

func (a *Allinpay) VerifyNotification(_ context.Context, rawBody string, _ map[string]string) (*payment.PaymentNotification, error) {
	params, err := parseAllinpayParams(rawBody)
	if err != nil {
		return nil, fmt.Errorf("allinpay parse notification: %w", err)
	}
	if err := a.verifyParams(params); err != nil {
		return nil, fmt.Errorf("allinpay verify notification: %w", err)
	}
	if err := a.validateMerchant(params); err != nil {
		return nil, fmt.Errorf("allinpay notification: %w", err)
	}
	orderID := strings.TrimSpace(params["reqsn"])
	if orderID == "" {
		// Older SYB notification schemas call the merchant order number
		// cusorderid, while unitorder callbacks may use reqsn.
		orderID = strings.TrimSpace(params["cusorderid"])
	}
	if orderID == "" {
		return nil, fmt.Errorf("allinpay notification is missing the merchant order number")
	}
	amount, err := parseAllinpayAmount(params["trxamt"])
	if err != nil {
		return nil, fmt.Errorf("allinpay notification: %w", err)
	}
	status := allinpayProviderStatus(params["trxstatus"])
	if status == payment.ProviderStatusPending {
		return nil, fmt.Errorf("allinpay notification is not in a final transaction state")
	}
	if status == payment.ProviderStatusPaid {
		// Notification handlers expect "success" so the service can run
		// NotificationConfirmer before crediting the account. QueryOrder uses
		// "paid" for the same upstream transaction status.
		status = payment.ProviderStatusSuccess
	}
	return &payment.PaymentNotification{
		TradeNo:  strings.TrimSpace(params["trxid"]),
		OrderID:  orderID,
		Amount:   payment.MinorUnitToAmount(amount, payment.DefaultPaymentCurrency),
		Status:   status,
		RawData:  rawBody,
		Metadata: a.MerchantIdentityMetadata(),
	}, nil
}

// ConfirmNotification checks the signed notification against an authenticated
// query before the service credits the user's balance.
func (a *Allinpay) ConfirmNotification(ctx context.Context, notification *payment.PaymentNotification) error {
	if notification == nil || notification.Status != payment.ProviderStatusSuccess {
		return nil
	}
	resp, err := a.query(ctx, strings.TrimSpace(notification.OrderID), "")
	if err != nil {
		return fmt.Errorf("allinpay confirm notification query: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return allinpayResponseError("confirm notification", resp)
	}
	if allinpayProviderStatus(resp["trxstatus"]) != payment.ProviderStatusPaid {
		return fmt.Errorf("allinpay confirm notification: upstream order is not paid")
	}
	upstreamOrderID := strings.TrimSpace(resp["reqsn"])
	if upstreamOrderID == "" {
		upstreamOrderID = strings.TrimSpace(resp["cusorderid"])
	}
	if upstreamOrderID != "" && upstreamOrderID != strings.TrimSpace(notification.OrderID) {
		return fmt.Errorf("allinpay confirm notification: merchant order number mismatch")
	}
	amount, err := parseAllinpayAmount(resp["trxamt"])
	if err != nil {
		return fmt.Errorf("allinpay confirm notification: %w", err)
	}
	upstreamAmount := payment.MinorUnitToAmount(amount, payment.DefaultPaymentCurrency)
	if math.Abs(upstreamAmount-notification.Amount) > 0.005 {
		return fmt.Errorf("allinpay confirm notification: amount mismatch")
	}
	actualTradeNo := strings.TrimSpace(resp["trxid"])
	if actualTradeNo == "" {
		return fmt.Errorf("allinpay confirm notification: upstream transaction number is missing")
	}
	if expected := strings.TrimSpace(notification.TradeNo); expected != "" && expected != actualTradeNo {
		return fmt.Errorf("allinpay confirm notification: transaction number mismatch")
	}
	notification.TradeNo = actualTradeNo
	return nil
}

func (a *Allinpay) Refund(ctx context.Context, req payment.RefundRequest) (*payment.RefundResponse, error) {
	amount, err := payment.AmountToMinorUnit(req.Amount, payment.DefaultPaymentCurrency)
	if err != nil {
		return nil, fmt.Errorf("allinpay refund amount: %w", err)
	}
	if amount <= 0 {
		return nil, fmt.Errorf("allinpay refund amount must be greater than zero")
	}
	if strings.TrimSpace(req.OrderID) == "" && strings.TrimSpace(req.TradeNo) == "" {
		return nil, fmt.Errorf("allinpay refund requires the original order number or transaction number")
	}
	params := a.baseRequestParams()
	params["reqsn"] = allinpayRefundRequestNumber(req.OrderID, req.TradeNo, amount)
	params["trxamt"] = strconv.FormatInt(amount, 10)
	if strings.TrimSpace(req.TradeNo) != "" {
		params["oldtrxid"] = strings.TrimSpace(req.TradeNo)
	} else {
		params["oldreqsn"] = strings.TrimSpace(req.OrderID)
	}
	if remark := truncateUTF8(strings.TrimSpace(req.Reason), 300); remark != "" {
		params["remark"] = remark
	}
	if notifyURL := strings.TrimSpace(a.config["notifyUrl"]); notifyURL != "" {
		params["notify_url"] = notifyURL
	}
	resp, err := a.post(ctx, "/tranx/refund", params)
	if err != nil {
		return nil, fmt.Errorf("allinpay refund: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return nil, allinpayResponseError("refund", resp)
	}
	status := allinpayRefundStatus(resp["trxstatus"])
	return &payment.RefundResponse{RefundID: strings.TrimSpace(resp["trxid"]), Status: status}, nil
}

func (a *Allinpay) QueryRefund(ctx context.Context, req payment.RefundQueryRequest) (*payment.RefundResponse, error) {
	refundID := strings.TrimSpace(req.RefundID)
	if refundID == "" {
		return nil, fmt.Errorf("allinpay query refund requires a refund transaction number")
	}
	resp, err := a.query(ctx, "", refundID)
	if err != nil {
		return nil, fmt.Errorf("allinpay query refund: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return nil, allinpayResponseError("query refund", resp)
	}
	return &payment.RefundResponse{RefundID: refundID, Status: allinpayRefundStatus(resp["trxstatus"])}, nil
}

func (a *Allinpay) CancelPayment(ctx context.Context, orderID string) error {
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return fmt.Errorf("allinpay close order requires a merchant order number")
	}
	params := a.baseRequestParams()
	params["oldreqsn"] = orderID
	resp, err := a.post(ctx, "/tranx/close", params)
	if err != nil {
		return fmt.Errorf("allinpay close order: %w", err)
	}
	if resp["retcode"] != allinpaySuccessCode {
		return allinpayResponseError("close order", resp)
	}
	return nil
}

func (a *Allinpay) query(ctx context.Context, orderID, tradeNo string) (map[string]string, error) {
	params := a.baseRequestParams()
	if strings.TrimSpace(tradeNo) != "" {
		params["trxid"] = strings.TrimSpace(tradeNo)
	} else if strings.TrimSpace(orderID) != "" {
		params["reqsn"] = strings.TrimSpace(orderID)
	} else {
		return nil, fmt.Errorf("allinpay query requires reqsn or trxid")
	}
	return a.post(ctx, "/tranx/query", params)
}

func (a *Allinpay) baseRequestParams() map[string]string {
	params := map[string]string{
		"cusid":     strings.TrimSpace(a.config["cusId"]),
		"appid":     strings.TrimSpace(a.config["appId"]),
		"version":   allinpayVersion,
		"randomstr": allinpayRandomString(),
		"signtype":  "RSA2",
	}
	if orgID := strings.TrimSpace(a.config["orgId"]); orgID != "" {
		params["orgid"] = orgID
	}
	return params
}

func (a *Allinpay) post(ctx context.Context, path string, params map[string]string) (map[string]string, error) {
	signature, err := signAllinpayParams(params, a.privateKey)
	if err != nil {
		return nil, fmt.Errorf("sign request: %w", err)
	}
	params["sign"] = signature
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiBase()+path, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	request.Header.Set("Accept", "application/json")
	client := a.httpClient
	if client == nil {
		client = &http.Client{Timeout: allinpayHTTPTimeout}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, allinpayMaxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(body) > allinpayMaxResponseSize {
		return nil, fmt.Errorf("response exceeds %d bytes", allinpayMaxResponseSize)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", response.StatusCode)
	}
	result, err := parseAllinpayParams(string(body))
	if err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	retcode := strings.TrimSpace(result["retcode"])
	if retcode == "" {
		return nil, fmt.Errorf("response is missing retcode")
	}
	// Allinpay signs successful API responses. Failure responses may contain
	// only retcode/retmsg, so return those to the caller for an actionable
	// error instead of masking the upstream rejection as a missing signature.
	// Callers must still require SUCCESS before using any response data.
	if retcode != allinpaySuccessCode {
		return result, nil
	}
	if err := a.verifyParams(result); err != nil {
		return nil, fmt.Errorf("verify response: %w", err)
	}
	if err := a.validateMerchant(result); err != nil {
		return nil, fmt.Errorf("response merchant mismatch: %w", err)
	}
	return result, nil
}

func (a *Allinpay) apiBase() string {
	if strings.EqualFold(a.config["environment"], "test") {
		return allinpayTestBaseURL
	}
	return allinpayProdBaseURL
}

func (a *Allinpay) verifyParams(params map[string]string) error {
	if !strings.EqualFold(strings.TrimSpace(params["signtype"]), "RSA2") {
		return fmt.Errorf("missing or unsupported signtype")
	}
	signText := strings.TrimSpace(params["sign"])
	if signText == "" {
		return fmt.Errorf("missing sign")
	}
	signature, err := base64.StdEncoding.DecodeString(signText)
	if err != nil {
		return fmt.Errorf("invalid RSA2 signature encoding")
	}
	digest := sha256.Sum256([]byte(allinpaySignatureSource(params)))
	if err := rsa.VerifyPKCS1v15(a.publicKey, crypto.SHA256, digest[:], signature); err != nil {
		return fmt.Errorf("invalid RSA2 signature")
	}
	return nil
}

func (a *Allinpay) validateMerchant(params map[string]string) error {
	if actual := strings.TrimSpace(params["cusid"]); actual != strings.TrimSpace(a.config["cusId"]) {
		return fmt.Errorf("cusid mismatch")
	}
	if actual := strings.TrimSpace(params["appid"]); actual != strings.TrimSpace(a.config["appId"]) {
		return fmt.Errorf("appid mismatch")
	}
	return nil
}

func signAllinpayParams(params map[string]string, privateKey *rsa.PrivateKey) (string, error) {
	digest := sha256.Sum256([]byte(allinpaySignatureSource(params)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(signature), nil
}

func allinpaySignatureSource(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key, value := range params {
		if key != "sign" && value != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+params[key])
	}
	return strings.Join(parts, "&")
}

func parseAllinpayParams(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("empty message")
	}
	if strings.HasPrefix(raw, "{") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			return nil, err
		}
		params := make(map[string]string, len(fields))
		for key, value := range fields {
			var stringValue string
			if err := json.Unmarshal(value, &stringValue); err == nil {
				params[key] = stringValue
			} else {
				params[key] = string(value)
			}
		}
		return params, nil
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, err
	}
	params := make(map[string]string, len(values))
	for key, entries := range values {
		if len(entries) != 1 {
			return nil, fmt.Errorf("duplicate field %q", key)
		}
		params[key] = entries[0]
	}
	return params, nil
}

func allinpayProviderStatus(status string) string {
	switch strings.TrimSpace(status) {
	case allinpayPaidStatus:
		return payment.ProviderStatusPaid
	case "", allinpayPendingStatus, allinpayPendingStatus2:
		return payment.ProviderStatusPending
	default:
		return payment.ProviderStatusFailed
	}
}

func allinpayRefundStatus(status string) string {
	switch strings.TrimSpace(status) {
	case allinpayPaidStatus:
		return payment.ProviderStatusSuccess
	case "", allinpayPendingStatus, allinpayPendingStatus2:
		return payment.ProviderStatusPending
	default:
		return payment.ProviderStatusFailed
	}
}

func allinpayResponseError(action string, params map[string]string) error {
	message := strings.TrimSpace(params["errmsg"])
	if message == "" {
		message = strings.TrimSpace(params["retmsg"])
	}
	if message == "" {
		message = "upstream rejected the request"
	}
	return fmt.Errorf("%s failed (retcode=%s, trxstatus=%s): %s", action, params["retcode"], params["trxstatus"], message)
}

func parseAllinpayAmount(value string) (int64, error) {
	amount, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || amount < 0 {
		return 0, fmt.Errorf("invalid transaction amount")
	}
	return amount, nil
}

func parseAllinpayTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parsed, err := time.ParseInLocation("20060102150405", value, time.FixedZone("CST", 8*60*60))
	if err != nil {
		return ""
	}
	return parsed.UTC().Format(time.RFC3339)
}

func allinpayRandomString() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}

func allinpayRefundRequestNumber(orderID, tradeNo string, amount int64) string {
	input := strings.TrimSpace(orderID) + ":" + strings.TrimSpace(tradeNo) + ":" + strconv.FormatInt(amount, 10)
	digest := sha256.Sum256([]byte(input))
	return "R" + hex.EncodeToString(digest[:16])
}

func truncateUTF8(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	value = value[:maxBytes]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}

func parseAllinpayPrivateKey(value string) (*rsa.PrivateKey, error) {
	data := []byte(strings.TrimSpace(value))
	if block, _ := pem.Decode(data); block != nil {
		if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if rsaKey, ok := key.(*rsa.PrivateKey); ok {
				return rsaKey, nil
			}
		}
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	decoded, err := decodeAllinpayBase64(data)
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKCS8PrivateKey(decoded); err == nil {
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
	}
	return x509.ParsePKCS1PrivateKey(decoded)
}

func parseAllinpayPublicKey(value string) (*rsa.PublicKey, error) {
	data := []byte(strings.TrimSpace(value))
	if block, _ := pem.Decode(data); block != nil {
		switch block.Type {
		case "CERTIFICATE":
			certificate, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			key, ok := certificate.PublicKey.(*rsa.PublicKey)
			if !ok {
				return nil, fmt.Errorf("certificate does not contain an RSA key")
			}
			return key, nil
		case "RSA PUBLIC KEY":
			return x509.ParsePKCS1PublicKey(block.Bytes)
		default:
			key, err := x509.ParsePKIXPublicKey(block.Bytes)
			if err != nil {
				return nil, err
			}
			rsaKey, ok := key.(*rsa.PublicKey)
			if !ok {
				return nil, fmt.Errorf("public key is not RSA")
			}
			return rsaKey, nil
		}
	}
	decoded, err := decodeAllinpayBase64(data)
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKIXPublicKey(decoded); err == nil {
		if rsaKey, ok := key.(*rsa.PublicKey); ok {
			return rsaKey, nil
		}
	}
	return x509.ParsePKCS1PublicKey(decoded)
}

func decodeAllinpayBase64(data []byte) ([]byte, error) {
	clean := make([]byte, 0, len(data))
	for _, b := range data {
		if b != ' ' && b != '\n' && b != '\r' && b != '\t' {
			clean = append(clean, b)
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(string(clean))
	if err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(string(clean))
}

var _ payment.Provider = (*Allinpay)(nil)
var _ payment.CancelableProvider = (*Allinpay)(nil)
var _ payment.RefundQueryProvider = (*Allinpay)(nil)
var _ payment.NotificationConfirmer = (*Allinpay)(nil)
