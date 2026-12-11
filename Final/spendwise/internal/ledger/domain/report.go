package domain

import (
	"sort"
	"time"
)

// SpendingByCategory is the raw aggregate returned by the repository.
type SpendingByCategory struct {
	Category string
	Spent    int64
	Count    int
}

// Totals is the raw income/expense aggregate of a period.
type Totals struct {
	SpentMinor  int64
	IncomeMinor int64
	Count       int
}

// BuildSummary merges spending aggregates with the budgets that intersect the
// period into the report returned by GET /api/reports/summary.
//
// Budget semantics: budgets are monthly. For a multi-month period the limits
// of every month inside the range are summed per category, so a report over
// Q4 compares real spending with the Q4 budget.
func BuildSummary(from, to time.Time, spending []SpendingByCategory, budgets []Budget, totals Totals, generatedAt time.Time) Summary {
	limits := make(map[string]int64, len(budgets))
	for _, b := range budgets {
		limits[b.Category] += b.LimitMinor
	}

	spent := make(map[string]int64, len(spending))
	counts := make(map[string]int, len(spending))
	categories := make([]string, 0, len(spending)+len(budgets))
	seen := make(map[string]struct{}, len(spending)+len(budgets))

	for _, s := range spending {
		spent[s.Category] = s.Spent
		counts[s.Category] = s.Count
		if _, ok := seen[s.Category]; !ok {
			seen[s.Category] = struct{}{}
			categories = append(categories, s.Category)
		}
	}
	for _, b := range budgets {
		if _, ok := seen[b.Category]; !ok {
			seen[b.Category] = struct{}{}
			categories = append(categories, b.Category)
		}
	}

	summary := Summary{
		From:              from.UTC(),
		To:                to.UTC(),
		Currency:          DefaultCurrency,
		TotalSpentMinor:   totals.SpentMinor,
		TotalIncomeMinor:  totals.IncomeMinor,
		NetMinor:          totals.IncomeMinor - totals.SpentMinor,
		TransactionsCount: totals.Count,
		Categories:        make([]CategoryReport, 0, len(categories)),
		GeneratedAt:       generatedAt.UTC(),
	}

	for _, category := range categories {
		limit := limits[category]
		s := spent[category]
		remaining := limit - s
		if limit == 0 {
			remaining = 0
		}
		report := CategoryReport{
			Category:          category,
			SpentMinor:        s,
			LimitMinor:        limit,
			RemainingMinor:    remaining,
			UsagePercent:      UsagePercent(s, limit),
			Exceeded:          limit > 0 && s > limit,
			TransactionsCount: counts[category],
		}
		summary.Categories = append(summary.Categories, report)

		if limit > 0 {
			summary.BudgetLimitMinor += limit
			summary.BudgetSpentMinor += s
		}
	}
	summary.BudgetUsage = UsagePercent(summary.BudgetSpentMinor, summary.BudgetLimitMinor)

	sort.SliceStable(summary.Categories, func(i, j int) bool {
		a, b := summary.Categories[i], summary.Categories[j]
		if a.SpentMinor != b.SpentMinor {
			return a.SpentMinor > b.SpentMinor
		}
		return a.Category < b.Category
	})

	return summary
}
