package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type transactionRow struct {
	Entry                                       entry
	DisplayAmount, DisplayCategory, DisplayDate string
}

type categoryTotal struct {
	Name, ID, Amount string
	Width            float64
}

type merchantTotal struct {
	Name, Amount string
	Visits       int
}

type historyView struct {
	Merchants                                             []merchantTotal
	Rows                                                  []transactionRow
	Categories                                            []categoryTotal
	MonthAmount, YearAmount, AverageAmount, RollingAmount string
	AverageMonths                                         int
	MonthLabel, YearLabel                                 string
	Period, SelectedCategory                              string
	PeriodLabel, PeriodAmount, PeriodDate, Previous, Next string
}

var months = [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

func makeHistory(entries []entry, now time.Time, period, selectedCategory, at string) historyView {
	if period != "year" && period != "all" {
		period = "month"
	}
	if categoryName(selectedCategory) == "" {
		selectedCategory = ""
	}
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	today := now.Format(time.DateOnly)
	monthKey, yearKey := monthStart.Format(time.DateOnly), yearStart.Format(time.DateOnly)
	rollingStart := monthStart.AddDate(-1, 0, 0).Format(time.DateOnly)
	view := historyView{Period: period, SelectedCategory: selectedCategory,
		MonthLabel: months[now.Month()-1], YearLabel: fmt.Sprint(now.Year()),
		AverageAmount: "—", RollingAmount: "—"}
	var month, year, pastYear, periodNet int64
	periodStart, periodEnd, viewPeriod := "", "", now
	if period != "all" {
		format := "2006-01"
		if period == "year" {
			format = "2006"
		}
		if requested, err := time.ParseInLocation(format, at, now.Location()); err == nil && requested.Year() >= 1900 && !requested.After(now) {
			viewPeriod = requested
		}
		start := time.Date(viewPeriod.Year(), viewPeriod.Month(), 1, 0, 0, 0, 0, now.Location())
		step := 1
		view.PeriodLabel = fmt.Sprintf("%s %d", months[viewPeriod.Month()-1], viewPeriod.Year())
		if period == "year" {
			start = time.Date(viewPeriod.Year(), 1, 1, 0, 0, 0, 0, now.Location())
			step = 12
			view.PeriodLabel = fmt.Sprint(viewPeriod.Year())
		}
		end := start.AddDate(0, step, 0)
		periodStart, periodEnd = start.Format(time.DateOnly), end.Format(time.DateOnly)
		view.PeriodDate = start.Format(format)
		if prev := start.AddDate(0, -step, 0); prev.Year() >= 1900 {
			view.Previous = prev.Format(format)
		}
		if !end.After(now) {
			view.Next = end.Format(format)
		}
	} else {
		view.PeriodLabel = "Tout l’historique"
	}
	first := ""
	totals := map[string]int64{}
	type merchantStats struct {
		name   string
		visits int
		cents  int64
	}
	merchants := map[string]merchantStats{}
	for _, e := range entries {
		amount, _ := parseAmount(e.Amount)
		net := amount
		if e.Kind == "refund" {
			net = -net
		}
		if e.Kind != "transfer" && e.Date <= today {
			if first == "" || e.Date < first {
				first = e.Date
			}
			if e.Date >= monthKey {
				month += net
			}
			if e.Date >= yearKey {
				year += net
			}
			if e.Date >= rollingStart && e.Date < monthKey {
				pastYear += net
			}
		}
		if period != "all" && (e.Date < periodStart || e.Date >= periodEnd) {
			continue
		}
		breakdown := make(map[string]int64)
		if e.Kind != "transfer" {
			remainder := net
			for _, l := range e.Lines {
				if l.Override == "" || l.Override == e.Category {
					continue
				}
				value, _ := parseAmount(l.Amount)
				if e.Kind == "refund" {
					value = -value
				}
				breakdown[l.Override] += value
				remainder -= value
			}
			breakdown[e.Category] += remainder
			for id, value := range breakdown {
				totals[id] += value
			}
		}
		if selectedCategory != "" && breakdown[selectedCategory] == 0 {
			continue
		}
		name := categoryName(e.Category)
		if e.Kind == "transfer" {
			name = "Transfert"
		} else if e.Kind == "refund" {
			name = "Remboursement · " + name
		}
		if len(breakdown) > 1 && e.Kind != "transfer" {
			if e.Kind == "refund" {
				name = "Remboursement · Plusieurs catégories"
			} else {
				name = "Plusieurs catégories"
			}
		}
		if selectedCategory != "" {
			net = breakdown[selectedCategory]
		}
		if e.Kind != "transfer" {
			periodNet += net
			key := strings.ToLower(strings.Join(strings.Fields(e.Merchant), " "))
			item := merchants[key]
			if item.name == "" {
				item.name = e.Merchant
			}
			item.cents += net
			if e.Kind == "expense" {
				item.visits++
			}
			merchants[key] = item
		}
		date, _ := time.Parse(time.DateOnly, e.Date)
		dateLabel := fmt.Sprintf("%d %s %d", date.Day(), months[date.Month()-1], date.Year())
		view.Rows = append(view.Rows, transactionRow{e, dollars(net), name, dateLabel})
	}
	view.MonthAmount, view.YearAmount, view.PeriodAmount = dollars(month), dollars(year), dollars(periodNet)
	if first != "" {
		earliest, _ := time.Parse(time.DateOnly, first)
		start := time.Date(earliest.Year(), earliest.Month(), 1, 0, 0, 0, 0, now.Location())
		// An initial partial month is omitted, as is the current month.
		if earliest.Day() != 1 {
			start = start.AddDate(0, 1, 0)
		}
		if start.Before(monthStart) {
			count := (monthStart.Year()-start.Year())*12 + int(monthStart.Month()-start.Month())
			if count > 12 {
				count = 12
			}
			windowStart := monthStart.AddDate(0, -count, 0).Format(time.DateOnly)
			var total int64
			for _, e := range entries {
				if e.Kind == "transfer" || e.Date < windowStart || e.Date >= monthKey {
					continue
				}
				value, _ := parseAmount(e.Amount)
				if e.Kind == "refund" {
					total -= value
				} else {
					total += value
				}
			}
			half := int64(count) / 2
			if total < 0 {
				half = -half
			}
			view.AverageAmount, view.AverageMonths = dollars((total+half)/int64(count)), count
			if count == 12 {
				view.RollingAmount = dollars(pastYear)
			}
		}
	}

	order := make([]string, 0, len(totals))
	for id, value := range totals {
		if value != 0 {
			order = append(order, id)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if totals[order[i]] == totals[order[j]] {
			return strings.Compare(categoryName(order[i]), categoryName(order[j])) < 0
		}
		return totals[order[i]] > totals[order[j]]
	})
	for _, id := range order {
		var width float64
		if totals[id] > 0 && totals[order[0]] > 0 {
			width = 100 * float64(totals[id]) / float64(totals[order[0]])
		}
		view.Categories = append(view.Categories, categoryTotal{categoryName(id), id, dollars(totals[id]), width})
	}
	repeated := make([]merchantStats, 0, len(merchants))
	for _, item := range merchants {
		if item.visits >= 2 && item.cents > 0 {
			repeated = append(repeated, item)
		}
	}
	sort.Slice(repeated, func(i, j int) bool {
		if repeated[i].cents != repeated[j].cents {
			return repeated[i].cents > repeated[j].cents
		}
		return repeated[i].name < repeated[j].name
	})
	for _, item := range repeated[:min(5, len(repeated))] {
		view.Merchants = append(view.Merchants, merchantTotal{item.name, dollars(item.cents), item.visits})
	}
	return view
}
