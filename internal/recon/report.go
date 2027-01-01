package recon

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"
)

// order is most urgent first: anything that could charge a resident twice leads.
var order = []Kind{DoublePayRisk, DuplicateSchedule, DuplicatePayment, PartiallyPaid, MissedAutopay, FailedAutopay,
	SettledNotPosted, PostedNotSettled, DuplicatePosting, AmountMismatch, Misposted, NeedsReview}

var rank = func() map[Kind]int {
	m := map[Kind]int{}
	for i, k := range order {
		m[k] = i
	}
	return m
}()

// WriteCSV writes the work list that staff open in a spreadsheet.
func WriteCSV(w io.Writer, exs []Exception) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"kind", "account", "period", "amount", "refs", "detail", "action"})
	for _, e := range exs {
		row := []string{string(e.Kind), e.Account, e.Period, e.Amount.String(), strings.Join(e.Refs, " "), e.Detail, e.Action}
		for i := range row {
			row[i] = safeCell(row[i])
		}
		cw.Write(row)
	}
	cw.Flush()
	return cw.Error()
}

// safeCell stops spreadsheets from running a value as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteSummary prints counts and the control totals.
func WriteSummary(w io.Writer, in Input, res Result) {
	count, sum := map[Kind]int{}, map[Kind]Cents{}
	for _, e := range res.Exceptions {
		count[e.Kind]++
		sum[e.Kind] += e.Amount
	}
	fmt.Fprintf(w, "Checked %d autopays, %d processor transactions, %d ledger entries (as of %s)\n\n",
		len(in.Schedules), len(in.Txns), len(in.Posts), in.AsOf.Format("2006-01-02"))
	fmt.Fprintf(w, "%-20s %6s %14s\n", "EXCEPTION", "COUNT", "AMOUNT")
	for _, k := range order {
		if count[k] > 0 {
			fmt.Fprintf(w, "%-20s %6d %14s\n", k, count[k], sum[k])
		}
	}
	fmt.Fprintf(w, "%-20s %6d\n\nCONTROL TOTALS\n", "TOTAL", len(res.Exceptions))
	line := func(label string, c Cents) { fmt.Fprintf(w, "%-46s %14s\n", label, c) }
	line("Processor: settled", res.Settled)
	line("Processor: pending but already posted", res.InTransit)
	line("Ledger: online payments posted", res.Posted)
	line("Difference", res.Settled+res.InTransit-res.Posted)
	line("Explained by the exceptions above", res.Explained)
	line("Unexplained (must be 0.00)", res.Unexplained)
	line("Ledger: check and cash (not at processor)", res.Offline)
}

// Compare lists what an answer file expected but the run missed, and the reverse.
func Compare(want map[string]int, got []Exception) (missed, extra []string) {
	left := map[string]int{}
	for k, n := range want {
		left[k] = n
	}
	for _, e := range got {
		if left[e.Key()] > 0 {
			left[e.Key()]--
		} else {
			extra = append(extra, e.Key())
		}
	}
	for k, n := range left {
		for ; n > 0; n-- {
			missed = append(missed, k)
		}
	}
	sort.Strings(missed)
	return
}
