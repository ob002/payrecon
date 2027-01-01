package recon

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// table is a CSV file addressed by column name.
type table struct {
	name string
	cols map[string]int
	rows [][]string
}

func readTable(r io.Reader, name string, required ...string) (*table, error) {
	cr := csv.NewReader(r) // rejects rows whose width differs from the header
	all, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%s: file is empty", name)
	}
	t := &table{name: name, cols: map[string]int{}, rows: all[1:]}
	for i, h := range all[0] {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if _, dup := t.cols[h]; dup {
			return nil, fmt.Errorf("%s: column %q appears twice", name, h)
		}
		t.cols[h] = i
	}
	for _, c := range required {
		if _, ok := t.cols[c]; !ok {
			return nil, fmt.Errorf("%s: missing column %q", name, c)
		}
	}
	return t, t.rejectCardNumbers()
}

func (t *table) get(row int, col string) string {
	return strings.TrimSpace(t.rows[row][t.cols[col]])
}

// errAt counts records, with the header as record 1.
func (t *table) errAt(row int, format string, a ...any) error {
	return fmt.Errorf("%s record %d: %s", t.name, row+2, fmt.Sprintf(format, a...))
}

// rejectCardNumbers stops the run if a cell looks like a full card number.
// ID columns are skipped: long numeric IDs pass the check digit by chance.
// The value itself is never printed.
func (t *table) rejectCardNumbers() error {
	for name, i := range t.cols {
		if name == "id" || strings.HasSuffix(name, "_id") {
			continue
		}
		for row := range t.rows {
			if looksLikeCard(t.rows[row][i]) {
				return t.errAt(row, "column %q looks like a full card number; mask the file and export again", name)
			}
		}
	}
	return nil
}

func looksLikeCard(s string) bool {
	s = strings.NewReplacer(" ", "", "-", "").Replace(s)
	if len(s) < 13 || len(s) > 19 || s[0] < '2' || s[0] > '6' {
		return false
	}
	sum := 0
	for i := 0; i < len(s); i++ {
		c := s[len(s)-1-i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// ParseCents reads "84.20" or "1,084.20" exactly, without floating point.
func ParseCents(s string) (Cents, error) {
	bad := errors.New("amount must be positive with at most 2 decimals, like 84.20")
	whole, frac, dot := strings.Cut(strings.TrimPrefix(strings.TrimSpace(s), "$"), ".")
	if parts := strings.Split(whole, ","); len(parts) > 1 {
		for i, p := range parts {
			if (i > 0 && len(p) != 3) || (i == 0 && (len(p) < 1 || len(p) > 3)) {
				return 0, bad
			}
		}
		whole = strings.Join(parts, "")
	}
	if whole == "" || len(whole) > 12 || len(frac) > 2 || (dot && frac == "") {
		return 0, bad
	}
	digits := whole + (frac + "00")[:2]
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, bad
		}
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n == 0 {
		return 0, bad
	}
	return Cents(n), nil
}

// common reads the fields every file has and checks the ID is unique.
func (t *table) common(row int, idCol, dateCol string, seen map[string]bool) (id, acct, period string, amt Cents, d time.Time, err error) {
	id, acct, period = t.get(row, idCol), t.get(row, "account"), t.get(row, "period")
	switch {
	case id == "":
		err = t.errAt(row, "%s is blank", idCol)
	case seen[id]:
		err = t.errAt(row, "%s %q appears twice; export one final row per item", idCol, id)
	case acct == "":
		err = t.errAt(row, "account is blank")
	}
	if err != nil {
		return
	}
	seen[id] = true
	if amt, err = ParseCents(t.get(row, "amount")); err != nil {
		err = t.errAt(row, "%v", err)
		return
	}
	if d, err = time.Parse(time.DateOnly, t.get(row, dateCol)); err != nil {
		err = t.errAt(row, "%s must be YYYY-MM-DD", dateCol)
	}
	return
}

// LoadSchedules reads scheduled.csv.
func LoadSchedules(r io.Reader) ([]Schedule, error) {
	t, err := readTable(r, "scheduled", "sched_id", "account", "period", "amount", "due_date")
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []Schedule{}
	for i := range t.rows {
		var s Schedule
		if s.ID, s.Account, s.Period, s.Amount, s.Due, err = t.common(i, "sched_id", "due_date", seen); err != nil {
			return nil, err
		}
		if s.Period == "" {
			return nil, t.errAt(i, "period is blank")
		}
		out = append(out, s)
	}
	return out, nil
}

// LoadTxns reads processor.csv.
func LoadTxns(r io.Reader) ([]Txn, error) {
	t, err := readTable(r, "processor", "txn_id", "sched_id", "account", "period", "amount", "status", "date")
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []Txn{}
	for i := range t.rows {
		var x Txn
		if x.ID, x.Account, x.Period, x.Amount, x.Date, err = t.common(i, "txn_id", "date", seen); err != nil {
			return nil, err
		}
		x.SchedID, x.Status = t.get(i, "sched_id"), strings.ToLower(t.get(i, "status"))
		switch x.Status {
		case "settled", "pending", "failed", "refunded":
		default:
			return nil, t.errAt(i, "unknown status %q; use settled, pending, failed or refunded", x.Status)
		}
		out = append(out, x)
	}
	return out, nil
}

// LoadPosts reads posted.csv.
func LoadPosts(r io.Reader) ([]Post, error) {
	t, err := readTable(r, "posted", "post_id", "txn_id", "account", "period", "amount", "method", "date")
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []Post{}
	for i := range t.rows {
		var p Post
		if p.ID, p.Account, p.Period, p.Amount, p.Date, err = t.common(i, "post_id", "date", seen); err != nil {
			return nil, err
		}
		p.TxnID, p.Method = t.get(i, "txn_id"), strings.ToLower(t.get(i, "method"))
		switch p.Method {
		case "online", "check", "cash":
		default:
			return nil, t.errAt(i, "unknown method %q; use online, check or cash", p.Method)
		}
		out = append(out, p)
	}
	return out, nil
}

// LoadExpected reads an answer file and returns how often each key should appear.
func LoadExpected(r io.Reader) (map[string]int, error) {
	t, err := readTable(r, "expected", "kind", "account", "period", "amount")
	if err != nil {
		return nil, err
	}
	want := map[string]int{}
	for i := range t.rows {
		amt, err := ParseCents(t.get(i, "amount"))
		if err != nil {
			return nil, t.errAt(i, "%v", err)
		}
		want[Exception{Kind: Kind(t.get(i, "kind")), Account: t.get(i, "account"), Period: t.get(i, "period"), Amount: amt}.Key()]++
	}
	return want, nil
}

// LoadFile opens path and passes it to one of the loaders above.
func LoadFile[T any](path string, load func(io.Reader) (T, error)) (T, error) {
	f, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, err
	}
	defer f.Close()
	return load(f)
}
