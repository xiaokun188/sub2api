package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

const (
	ledgerRevenueExpr  = "COALESCE(SUM(actual_cost), 0)"
	ledgerCostExpr     = "COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0)"
	ledgerStandardExpr = "COALESCE(SUM(total_cost), 0)"
	ledgerTokensExpr   = "COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens), 0)"
)

var ledgerSortColumns = map[string]string{
	"profit":   "profit",
	"revenue":  "revenue",
	"cost":     "cost",
	"tokens":   "total_tokens",
	"requests": "requests",
	"margin":   "margin",
}

func ledgerSortColumn(value, fallback string) string {
	if column, ok := ledgerSortColumns[value]; ok {
		return column
	}
	return fallback
}

func (r *usageLogRepository) GetLedgerSummary(ctx context.Context, startTime, endTime time.Time) (*usagestats.LedgerSummary, error) {
	var result usagestats.LedgerSummary
	err := scanSingleRow(ctx, r.sql, fmt.Sprintf(`
		SELECT COUNT(*), %s, %s, %s, %s
		FROM usage_logs
		WHERE created_at >= $1 AND created_at < $2
	`, ledgerTokensExpr, ledgerRevenueExpr, ledgerCostExpr, ledgerStandardExpr), []any{startTime, endTime},
		&result.Requests, &result.TotalTokens, &result.Revenue, &result.Cost, &result.StandardCost)
	if err != nil {
		return nil, err
	}
	result.Profit = result.Revenue - result.Cost
	if result.Revenue != 0 {
		result.Margin = result.Profit / result.Revenue
	}
	return &result, nil
}

func (r *usageLogRepository) GetLedgerTrend(ctx context.Context, startTime, endTime time.Time, granularity, timezone string) (results []usagestats.LedgerTrendPoint, err error) {
	if granularity != "hour" {
		granularity = "day"
	}
	if timezone == "" {
		timezone = "UTC"
	}
	bucket := fmt.Sprintf("date_trunc('%s', created_at AT TIME ZONE $3)", granularity)
	query := fmt.Sprintf(`
		SELECT TO_CHAR(%s, '%s') AS date,
		       COUNT(*) AS requests,
		       %s AS revenue,
		       %s AS cost
		FROM usage_logs
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY %s
		ORDER BY %s ASC
	`, bucket, map[string]string{"hour": "YYYY-MM-DD HH24:00", "day": "YYYY-MM-DD"}[granularity], ledgerRevenueExpr, ledgerCostExpr, bucket, bucket)
	rows, err := r.sql.QueryContext(ctx, query, startTime, endTime, timezone)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	results = make([]usagestats.LedgerTrendPoint, 0)
	for rows.Next() {
		var row usagestats.LedgerTrendPoint
		if err = rows.Scan(&row.Date, &row.Requests, &row.Revenue, &row.Cost); err != nil {
			return nil, err
		}
		row.Profit = row.Revenue - row.Cost
		results = append(results, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (r *usageLogRepository) GetModelLedgerStats(ctx context.Context, startTime, endTime time.Time, modelSource, sortBy string, limit int) (results []usagestats.ModelLedgerStat, err error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	modelExpr := resolveModelDimensionExpression(modelSource)
	sortColumn := ledgerSortColumn(sortBy, "profit")
	query := fmt.Sprintf(`
		WITH agg AS (
			SELECT %s AS model, COUNT(*) AS requests, %s AS total_tokens,
			       %s AS revenue, %s AS cost
			FROM usage_logs
			WHERE created_at >= $1 AND created_at < $2
			GROUP BY %s
		), ranked AS (
			SELECT model, requests, total_tokens, revenue, cost,
			       revenue - cost AS profit,
			       CASE WHEN revenue = 0 THEN 0 ELSE (revenue - cost) / revenue END AS margin
			FROM agg
			ORDER BY %s DESC, model ASC
			LIMIT $3
		)
		SELECT model, requests, total_tokens, revenue, cost, profit, margin
		FROM ranked ORDER BY %s DESC, model ASC
	`, modelExpr, ledgerTokensExpr, ledgerRevenueExpr, ledgerCostExpr, modelExpr, sortColumn, sortColumn)
	rows, err := r.sql.QueryContext(ctx, query, startTime, endTime, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	results = make([]usagestats.ModelLedgerStat, 0)
	for rows.Next() {
		var row usagestats.ModelLedgerStat
		if err = rows.Scan(&row.Model, &row.Requests, &row.TotalTokens, &row.Revenue, &row.Cost, &row.Profit, &row.Margin); err != nil {
			return nil, err
		}
		results = append(results, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (r *usageLogRepository) GetUserLedgerStats(ctx context.Context, startTime, endTime time.Time, sortBy string, limit int) (results []usagestats.UserLedgerStat, err error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	sortColumn := ledgerSortColumn(sortBy, "profit")
	query := fmt.Sprintf(`
		WITH agg AS (
			SELECT user_id, COUNT(*) AS requests, %s AS total_tokens,
			       %s AS revenue, %s AS cost
			FROM usage_logs
			WHERE created_at >= $1 AND created_at < $2
			GROUP BY user_id
		), ranked AS (
			SELECT user_id, requests, total_tokens, revenue, cost,
			       revenue - cost AS profit,
			       CASE WHEN revenue = 0 THEN 0 ELSE (revenue - cost) / revenue END AS margin
			FROM agg
			ORDER BY %s DESC, user_id ASC
			LIMIT $3
		), top_model AS (
			SELECT DISTINCT ON (user_id) user_id, model
			FROM (
				SELECT user_id, %s AS model, SUM(actual_cost) AS spend
				FROM usage_logs
				WHERE created_at >= $1 AND created_at < $2
				  AND user_id IN (SELECT user_id FROM ranked)
				GROUP BY user_id, %s
			) models
			ORDER BY user_id, spend DESC, model ASC
		)
		SELECT r.user_id, COALESCE(u.email, ''), COALESCE(u.username, ''),
		       r.requests, r.total_tokens, r.revenue, r.cost, r.profit,
		       COALESCE(tm.model, '')
		FROM ranked r
		LEFT JOIN top_model tm ON tm.user_id = r.user_id
		LEFT JOIN users u ON u.id = r.user_id
		ORDER BY r.%s DESC, r.user_id ASC
	`, ledgerTokensExpr, ledgerRevenueExpr, ledgerCostExpr, sortColumn, rawUsageLogModelColumn, rawUsageLogModelColumn, sortColumn)
	rows, err := r.sql.QueryContext(ctx, query, startTime, endTime, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	results = make([]usagestats.UserLedgerStat, 0)
	for rows.Next() {
		var row usagestats.UserLedgerStat
		if err = rows.Scan(&row.UserID, &row.Email, &row.Username, &row.Requests, &row.TotalTokens, &row.Revenue, &row.Cost, &row.Profit, &row.TopModel); err != nil {
			return nil, err
		}
		results = append(results, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (r *usageLogRepository) GetUserModelLedgerStats(ctx context.Context, startTime, endTime time.Time, modelSource string, limit int, userID *int64) (results []usagestats.UserModelLedgerStat, err error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	modelExpr := resolveModelDimensionExpressionWithAlias(modelSource, "ul")
	args := []any{startTime, endTime}
	where := "ul.created_at >= $1 AND ul.created_at < $2"
	if userID != nil && *userID > 0 {
		where += " AND ul.user_id = $3"
		args = append(args, *userID)
	}
	limitPlaceholder := len(args) + 1
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT ul.user_id, COALESCE(u.email, ''), %s AS model,
		       COUNT(*) AS requests, %s AS total_tokens,
		       %s AS revenue, %s AS cost,
		       %s - %s AS profit
		FROM usage_logs ul
		LEFT JOIN users u ON u.id = ul.user_id
		WHERE %s
		GROUP BY ul.user_id, u.email, %s
		ORDER BY revenue DESC, ul.user_id ASC, model ASC
		LIMIT $%d
	`, modelExpr, ledgerTokensExprForAlias("ul"), ledgerRevenueExprForAlias("ul"), ledgerCostExprForAlias("ul"), ledgerRevenueExprForAlias("ul"), ledgerCostExprForAlias("ul"), where, modelExpr, limitPlaceholder)
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	results = make([]usagestats.UserModelLedgerStat, 0)
	for rows.Next() {
		var row usagestats.UserModelLedgerStat
		if err = rows.Scan(&row.UserID, &row.Email, &row.Model, &row.Requests, &row.TotalTokens, &row.Revenue, &row.Cost, &row.Profit); err != nil {
			return nil, err
		}
		results = append(results, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func ledgerTokensExprForAlias(alias string) string {
	return fmt.Sprintf("COALESCE(SUM(%s.input_tokens + %s.output_tokens + %s.cache_creation_tokens + %s.cache_read_tokens), 0)", alias, alias, alias, alias)
}

func ledgerRevenueExprForAlias(alias string) string {
	return fmt.Sprintf("COALESCE(SUM(%s.actual_cost), 0)", alias)
}

func ledgerCostExprForAlias(alias string) string {
	return fmt.Sprintf("COALESCE(SUM(COALESCE(%s.account_stats_cost, %s.total_cost) * COALESCE(%s.account_rate_multiplier, 1)), 0)", alias, alias, alias)
}
