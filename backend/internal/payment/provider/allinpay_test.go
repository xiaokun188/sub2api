//go:build unit

package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
)

type allinpayRoundTripper func(*http.Request) (*http.Response, error)

func (f allinpayRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestAllinpayPostReturnsUnsignedFailureReason(t *testing.T) {
	t.Parallel()

	merchantKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate merchant key: %v", err)
	}

	provider := &Allinpay{
		config:     map[string]string{"environment": "test"},
		privateKey: merchantKey,
		httpClient: &http.Client{Transport: allinpayRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/apiweb/unitorder/pay" {
				t.Fatalf("request path = %q", req.URL.Path)
			}
			body := url.Values{"retcode": {"FAIL"}, "retmsg": {"invalid paytype"}}.Encode()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		})},
	}

	response, err := provider.post(context.Background(), "/unitorder/pay", map[string]string{
		"appid":    "app-1",
		"cusid":    "cus-1",
		"signtype": "RSA2",
	})
	if err != nil {
		t.Fatalf("post failure response: %v", err)
	}
	if response["retcode"] != "FAIL" {
		t.Fatalf("retcode = %q, want FAIL", response["retcode"])
	}
	if got := allinpayResponseError("create payment", response).Error(); !strings.Contains(got, "invalid paytype") {
		t.Fatalf("failure reason = %q, want upstream retmsg", got)
	}
}

func TestAllinpayCreatePaymentAllowsOmittedPayType(t *testing.T) {
	t.Parallel()

	merchantKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate merchant key: %v", err)
	}
	platformKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate platform key: %v", err)
	}

	responseParams := map[string]string{
		"appid":     "app-1",
		"cusid":     "cus-1",
		"payinfo":   "https://pay.example.com/qr/order-1",
		"randomstr": "nonce-1",
		"reqsn":     "order-1",
		"retcode":   allinpaySuccessCode,
		"signtype":  "RSA2",
		"trxid":     "txn-1",
	}
	signature, err := signAllinpayParams(responseParams, platformKey)
	if err != nil {
		t.Fatalf("sign success response: %v", err)
	}
	responseParams["sign"] = signature
	responseBody := url.Values{}
	for key, value := range responseParams {
		responseBody.Set(key, value)
	}

	var requestParams url.Values
	provider := &Allinpay{
		config: map[string]string{
			"appId":       "app-1",
			"cusId":       "cus-1",
			"notifyUrl":   "https://merchant.example.com/api/v1/payment/webhook/allinpay",
			"environment": "test",
		},
		privateKey: merchantKey,
		publicKey:  &platformKey.PublicKey,
		httpClient: &http.Client{Transport: allinpayRoundTripper(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			requestParams, err = url.ParseQuery(string(body))
			if err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(responseBody.Encode())),
				Request:    req,
			}, nil
		})},
	}

	result, err := provider.CreatePayment(context.Background(), payment.CreatePaymentRequest{
		OrderID:     "order-1",
		Amount:      "1.00",
		Subject:     "Balance recharge",
		PaymentType: payment.TypeAlipay,
	})
	if err != nil {
		t.Fatalf("create payment without paytype: %v", err)
	}
	if requestParams.Has("paytype") {
		t.Fatalf("request unexpectedly included paytype=%q", requestParams.Get("paytype"))
	}
	if result.QRCode != responseParams["payinfo"] {
		t.Fatalf("qr_code = %q, want %q", result.QRCode, responseParams["payinfo"])
	}
}

func TestAllinpayVerifyNotificationSupportsCusorderidAndRSA2(t *testing.T) {
	t.Parallel()

	platformKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate platform key: %v", err)
	}
	params := map[string]string{
		"appid":      "app-1",
		"cusid":      "cus-1",
		"cusorderid": "order-8",
		"randomstr":  "nonce-1",
		"signtype":   "RSA2",
		"trxamt":     "1234",
		"trxid":      "txn-2",
		"trxstatus":  allinpayPaidStatus,
	}
	signature, err := signAllinpayParams(params, platformKey)
	if err != nil {
		t.Fatalf("sign notification: %v", err)
	}
	params["sign"] = signature
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}

	provider := &Allinpay{
		config:    map[string]string{"cusId": "cus-1", "appId": "app-1"},
		publicKey: &platformKey.PublicKey,
	}
	notification, err := provider.VerifyNotification(context.Background(), values.Encode(), nil)
	if err != nil {
		t.Fatalf("verify notification: %v", err)
	}
	if notification.OrderID != "order-8" {
		t.Fatalf("notification order ID = %q, want order-8", notification.OrderID)
	}
	if notification.Status != payment.ProviderStatusSuccess {
		t.Fatalf("notification status = %q, want success", notification.Status)
	}

	params["trxamt"] = "1235"
	values.Set("trxamt", params["trxamt"])
	if _, err := provider.VerifyNotification(context.Background(), values.Encode(), nil); err == nil {
		t.Fatal("expected modified notification amount to fail RSA2 verification")
	}
}

func TestAllinpayRefundStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		upstream string
		want     string
	}{
		{upstream: allinpayPaidStatus, want: payment.ProviderStatusSuccess},
		{upstream: allinpayPendingStatus, want: payment.ProviderStatusPending},
		{upstream: allinpayPendingStatus2, want: payment.ProviderStatusPending},
		{upstream: "3008", want: payment.ProviderStatusFailed},
	}
	for _, tt := range tests {
		t.Run(tt.upstream, func(t *testing.T) {
			t.Parallel()
			if got := allinpayRefundStatus(tt.upstream); got != tt.want {
				t.Fatalf("allinpayRefundStatus(%q) = %q, want %q", tt.upstream, got, tt.want)
			}
		})
	}
}
