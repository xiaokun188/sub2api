package admin

import (
	"log/slog"
	"sort"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type LedgerHandler struct {
	dashboardService *service.DashboardService
	paymentService   *service.PaymentService
	monitorService   *service.ChannelMonitorService
}

func NewLedgerHandler(dashboardService *service.DashboardService, paymentService *service.PaymentService, monitorService *service.ChannelMonitorService) *LedgerHandler {
	return &LedgerHandler{dashboardService: dashboardService, paymentService: paymentService, monitorService: monitorService}
}

func parseLedgerTimeRange(c *gin.Context) (time.Time, time.Time) {
	if c.Query("start_date") != "" || c.Query("end_date") != "" {
		return parseTimeRange(c)
	}
	userTZ := c.Query("timezone")
	now := timezone.NowInUserLocation(userTZ)
	start := timezone.StartOfDayInUserLocation(now.AddDate(0, 0, -29), userTZ)
	end := timezone.StartOfDayInUserLocation(now.AddDate(0, 0, 1), userTZ)
	return start, end
}

func (h *LedgerHandler) GetSummary(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	summary, err := h.dashboardService.GetLedgerSummary(c.Request.Context(), start, end)
	if err != nil {
		response.Error(c, 500, "Failed to get ledger summary")
		return
	}
	if h.paymentService != nil {
		summary.RechargeRevenue, summary.RechargeOrders, err = h.paymentService.GetRevenueInRange(c.Request.Context(), start, end)
		if err != nil {
			response.Error(c, 500, "Failed to get recharge revenue")
			return
		}
	}
	if h.monitorService != nil {
		monitorCost, checks, monitorErr := h.monitorService.GetMonitorCostSummary(c.Request.Context(), start, end)
		if monitorErr != nil {
			slog.Warn("ledger: failed to load channel monitor costs", "error", monitorErr)
		} else {
			summary.MonitorCost = monitorCost
			summary.MonitorChecks = checks
		}
	}
	summary.NetProfit = summary.Profit - summary.MonitorCost
	response.Success(c, summary)
}

func (h *LedgerHandler) GetTrend(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	granularity := c.DefaultQuery("granularity", "day")
	trend, err := h.dashboardService.GetLedgerTrend(c.Request.Context(), start, end, granularity, c.Query("timezone"))
	if err != nil {
		response.Error(c, 500, "Failed to get ledger trend")
		return
	}
	if h.monitorService != nil && granularity != "hour" {
		monitorTrend, monitorErr := h.monitorService.GetMonitorCostTrend(c.Request.Context(), start, end, c.Query("timezone"))
		if monitorErr != nil {
			slog.Warn("ledger: failed to load channel monitor cost trend", "error", monitorErr)
		} else {
			trendByDate := make(map[string]int, len(trend))
			for i := range trend {
				trendByDate[trend[i].Date] = i
			}
			for _, point := range monitorTrend {
				if index, ok := trendByDate[point.Date]; ok {
					trend[index].MonitorCost = point.Cost
					continue
				}
				trend = append(trend, usagestats.LedgerTrendPoint{Date: point.Date, MonitorCost: point.Cost})
			}
			sort.Slice(trend, func(i, j int) bool { return trend[i].Date < trend[j].Date })
		}
	}
	response.Success(c, gin.H{"trend": trend, "start_date": start.Format("2006-01-02"), "end_date": end.AddDate(0, 0, -1).Format("2006-01-02"), "granularity": granularity})
}

func (h *LedgerHandler) GetMonitorCosts(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	if h.monitorService == nil {
		response.Success(c, gin.H{"monitor_costs": []usagestats.MonitorCostStat{}})
		return
	}
	stats, err := h.monitorService.GetMonitorCostByMonitor(c.Request.Context(), start, end, parseLedgerLimit(c))
	if err != nil {
		response.Error(c, 500, "Failed to get channel monitor costs")
		return
	}
	response.Success(c, gin.H{"monitor_costs": stats, "start_date": start.Format("2006-01-02"), "end_date": end.AddDate(0, 0, -1).Format("2006-01-02")})
}

func parseLedgerLimit(c *gin.Context) int {
	value, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if value <= 0 {
		value = 50
	}
	if value > 500 {
		value = 500
	}
	return value
}

func (h *LedgerHandler) GetModelStats(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	stats, err := h.dashboardService.GetModelLedgerStats(c.Request.Context(), start, end, usagestats.NormalizeModelSource(c.Query("model_source")), c.DefaultQuery("sort_by", "profit"), parseLedgerLimit(c))
	if err != nil {
		response.Error(c, 500, "Failed to get model ledger stats")
		return
	}
	response.Success(c, gin.H{"models": stats, "start_date": start.Format("2006-01-02"), "end_date": end.AddDate(0, 0, -1).Format("2006-01-02")})
}

func (h *LedgerHandler) GetUserStats(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	stats, err := h.dashboardService.GetUserLedgerStats(c.Request.Context(), start, end, c.DefaultQuery("sort_by", "profit"), parseLedgerLimit(c))
	if err != nil {
		response.Error(c, 500, "Failed to get user ledger stats")
		return
	}
	response.Success(c, gin.H{"users": stats, "start_date": start.Format("2006-01-02"), "end_date": end.AddDate(0, 0, -1).Format("2006-01-02")})
}

func (h *LedgerHandler) GetUserModelStats(c *gin.Context) {
	start, end := parseLedgerTimeRange(c)
	var userID *int64
	if raw := c.Query("user_id"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			response.BadRequest(c, "Invalid user_id")
			return
		}
		userID = &parsed
	}
	stats, err := h.dashboardService.GetUserModelLedgerStats(c.Request.Context(), start, end, usagestats.NormalizeModelSource(c.Query("model_source")), parseLedgerLimit(c), userID)
	if err != nil {
		response.Error(c, 500, "Failed to get user model ledger stats")
		return
	}
	response.Success(c, gin.H{"user_models": stats, "start_date": start.Format("2006-01-02"), "end_date": end.AddDate(0, 0, -1).Format("2006-01-02")})
}
