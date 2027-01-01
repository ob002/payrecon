package recon

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func sch(id, acct, per string, amt Cents) Schedule {
	return Schedule{id, acct, per, amt, day("2026-12-28")}
}
func txn(id, sid, acct, per string, amt Cents, st string) Txn {
	return Txn{id, sid, acct, per, amt, st, day("2026-12-28")}
}
func post(id, tid, acct, per string, amt Cents, m string) Post {
	return Post{id, tid, acct, per, amt, m, day("2026-12-29")}
}

func TestRules(t *testing.T) {
	s := sch("S1", "A", "2026-12", 5000)
	S := []Schedule{s}
	auto := txn("T1", "S1", "A", "2026-12", 5000, "settled")
	autoPost := post("P1", "T1", "A", "2026-12", 5000, "online")
	future := s
	future.Due = day("2027-01-20")

	cases := []struct {
		name  string
		s     []Schedule
		t     []Txn
		p     []Post
		wants []string
	}{
		{"clean autopay", S, []Txn{auto}, []Post{autoPost}, nil},
		{"failed then settled", S, []Txn{txn("T0", "S1", "A", "2026-12", 5000, "failed"), auto}, []Post{autoPost}, nil},
		{"not due yet", []Schedule{future}, nil, nil, nil},
		{"pending and posted", S, []Txn{txn("T1", "S1", "A", "2026-12", 5000, "pending")}, []Post{autoPost}, nil},
		{"split posting that adds up", S, []Txn{auto}, []Post{post("P1", "T1", "A", "2026-12", 2000, "online"), post("P2", "T1", "A", "2026-12", 3000, "online")}, nil},
		{"missed", S, nil, nil, []string{"MISSED_AUTOPAY|A|2026-12|50.00"}},
		{"failed", S, []Txn{txn("T1", "S1", "A", "2026-12", 5000, "failed")}, nil, []string{"FAILED_AUTOPAY|A|2026-12|50.00"}},
		{"refunded", S, []Txn{txn("T1", "S1", "A", "2026-12", 5000, "refunded")}, nil, []string{"NEEDS_REVIEW|A|2026-12|50.00"}},
		{"paid by check before rerun", S, nil, []Post{post("P1", "", "A", "2026-12", 5000, "check")}, []string{"DOUBLE_PAY_RISK|A|2026-12|50.00"}},
		{"check with no period", S, nil, []Post{post("P1", "", "A", "", 5000, "check")}, []string{"DOUBLE_PAY_RISK|A|2026-12|50.00"}},
		{"paid early, autopay not due", []Schedule{future}, nil, []Post{post("P1", "", "A", "2026-12", 5000, "check")}, []string{"DOUBLE_PAY_RISK|A|2026-12|50.00"}},
		{"pending card before rerun", S, []Txn{txn("T1", "", "A", "2026-12", 5000, "pending")}, nil, []string{"DOUBLE_PAY_RISK|A|2026-12|50.00"}},
		{"pending autopay plus check", S, []Txn{txn("T1", "S1", "A", "2026-12", 5000, "pending")}, []Post{post("P2", "", "A", "2026-12", 5000, "check")}, []string{"DOUBLE_PAY_RISK|A|2026-12|50.00"}},
		{"part paid", S, nil, []Post{post("P1", "", "A", "2026-12", 2000, "cash")}, []string{"PARTIALLY_PAID|A|2026-12|30.00"}},
		{"autopay plus check", S, []Txn{auto}, []Post{autoPost, post("P2", "", "A", "2026-12", 5000, "check")}, []string{"DUPLICATE_PAYMENT|A|2026-12|50.00"}},
		{"not posted", S, []Txn{auto}, nil, []string{"SETTLED_NOT_POSTED|A|2026-12|50.00"}},
		{"posted twice", S, []Txn{auto}, []Post{autoPost, post("P2", "T1", "A", "2026-12", 5000, "online")}, []string{"DUPLICATE_POSTING|A|2026-12|50.00"}},
		{"ledger amount wrong", S, []Txn{auto}, []Post{post("P1", "T1", "A", "2026-12", 500, "online")}, []string{"AMOUNT_MISMATCH|A|2026-12|45.00"}},
		{"charged wrong amount", S, []Txn{txn("T1", "S1", "A", "2026-12", 5500, "settled")}, []Post{post("P1", "T1", "A", "2026-12", 5500, "online")}, []string{"AMOUNT_MISMATCH|A|2026-12|5.00"}},
		{"posted to wrong account", S, []Txn{auto}, []Post{post("P1", "T1", "B", "2026-12", 5000, "online")}, []string{"MISPOSTED|A|2026-12|50.00"}},
		{"failed but posted", S, []Txn{txn("T1", "S1", "A", "2026-12", 5000, "failed")}, []Post{autoPost}, []string{"FAILED_AUTOPAY|A|2026-12|50.00", "POSTED_NOT_SETTLED|A|2026-12|50.00"}},
		{"posted, unknown at processor", nil, nil, []Post{post("P1", "T9", "A", "2026-12", 5000, "online")}, []string{"POSTED_NOT_SETTLED|A|2026-12|50.00"}},
		{"scheduled twice", []Schedule{s, sch("S2", "A", "2026-12", 5000)}, []Txn{auto}, []Post{autoPost}, []string{"DUPLICATE_SCHEDULE|A|2026-12|50.00"}},
		{"check fits two bills", []Schedule{s, sch("S2", "A", "2026-11", 5000)}, []Txn{auto, txn("T2", "S2", "A", "2026-11", 5000, "settled")},
			[]Post{autoPost, post("P2", "T2", "A", "2026-11", 5000, "online"), post("P3", "", "A", "", 5000, "check")}, []string{"NEEDS_REVIEW|A||50.00"}},
		{"unknown autopay ID", nil, []Txn{txn("T1", "S9", "A", "2026-12", 5000, "settled")}, []Post{autoPost}, []string{"NEEDS_REVIEW|A|2026-12|50.00"}},
		{"no autopay, paid twice", nil, []Txn{txn("T1", "", "A", "2026-12", 5000, "settled")}, []Post{autoPost, post("P2", "", "A", "2026-12", 5000, "cash")}, []string{"DUPLICATE_PAYMENT|A|2026-12|50.00"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := Run(Input{c.s, c.t, c.p, day("2027-01-04"), 14})
			want := map[string]int{}
			for _, k := range c.wants {
				want[k]++
			}
			if missed, extra := Compare(want, res.Exceptions); len(missed)+len(extra) > 0 {
				t.Errorf("missed %v, extra %v", missed, extra)
			}
			if res.Unexplained != 0 {
				t.Errorf("unexplained %s", res.Unexplained)
			}
		})
	}
}

// A missed autopay must carry a warning when the same account holds a payment
// the tool could not place or confirm.
func TestHoldWarning(t *testing.T) {
	for _, p := range []Post{post("P1", "", "A", "", 4900, "check"), post("P1", "T9", "A", "2026-12", 5000, "online")} {
		res := Run(Input{[]Schedule{sch("S1", "A", "2026-12", 5000)}, nil, []Post{p}, day("2027-01-04"), 14})
		found := false
		for _, e := range res.Exceptions {
			if e.Kind == MissedAutopay {
				found = strings.Contains(e.Action, "First resolve")
			}
		}
		if !found {
			t.Errorf("no hold warning: %+v", res.Exceptions)
		}
	}
}

// Whatever the data, the control totals must tie out and repeat runs must agree.
func TestRandomDataTiesOut(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pick := func(xs ...string) string { return xs[rng.Intn(len(xs))] }
	for n := 0; n < 3000; n++ {
		in := Input{AsOf: day("2027-01-04"), Window: 14}
		amt := func() Cents { return Cents(1+rng.Intn(3)) * 1000 }
		for i := 0; i < rng.Intn(6); i++ {
			in.Schedules = append(in.Schedules, sch(fmt.Sprint("S", i), pick("A", "B"), pick("11", "12"), amt()))
		}
		for i := 0; i < rng.Intn(8); i++ {
			in.Txns = append(in.Txns, txn(fmt.Sprint("T", i), pick("", "S0", "S1", "S2", "S9"), pick("A", "B"), pick("", "11", "12"), amt(), pick("settled", "pending", "failed", "refunded")))
		}
		for i := 0; i < rng.Intn(8); i++ {
			in.Posts = append(in.Posts, post(fmt.Sprint("P", i), pick("", "T0", "T1", "T2", "T9"), pick("A", "B"), pick("", "11", "12"), amt(), pick("online", "online", "check", "cash")))
		}
		a, b := Run(in), Run(in)
		if a.Unexplained != 0 {
			t.Fatalf("run %d: unexplained %s\n%+v", n, a.Unexplained, in)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("run %d: two runs of the same input differ", n)
		}
	}
}

func TestParseCents(t *testing.T) {
	for in, want := range map[string]Cents{"84.20": 8420, "84": 8400, "84.2": 8420, "1,084.20": 108420, "$5.00": 500, "0.29": 29} {
		if got, err := ParseCents(in); err != nil || got != want {
			t.Errorf("%q = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-5.00", "0", "1.234", "1,08.20", "5.", "abc", "1e3", ".50"} {
		if got, err := ParseCents(in); err == nil {
			t.Errorf("%q accepted as %d", in, got)
		}
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	const h = "sched_id,account,period,amount,due_date\n"
	for name, c := range map[string][2]string{
		"card number":    {h + "S1,4111 1111 1111 1111,2026-12,5.00,2026-12-28\n", "full card number"},
		"duplicate ID":   {h + "S1,A,2026-12,5.00,2026-12-28\nS1,B,2026-12,5.00,2026-12-28\n", "appears twice"},
		"bad date":       {h + "S1,A,2026-12,5.00,12/28/2026\n", "YYYY-MM-DD"},
		"missing column": {"sched_id,account\nS1,A\n", "missing column"},
		"empty":          {"", "file is empty"},
	} {
		_, err := LoadSchedules(strings.NewReader(c[0]))
		if err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: got %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "4111") {
			t.Errorf("%s: error prints the card number", name)
		}
	}
	if got, err := LoadSchedules(strings.NewReader("\ufeff" + h + "S1,A,2026-12,5.00,2026-12-28\n")); err != nil || len(got) != 1 {
		t.Errorf("Excel-style file with BOM rejected: %v", err)
	}
}

func TestCSVCannotRunFormulas(t *testing.T) {
	var b bytes.Buffer
	WriteCSV(&b, []Exception{{Kind: NeedsReview, Account: "=1+1", Amount: 100}})
	if !strings.Contains(b.String(), ",'=1+1,") {
		t.Errorf("formula not neutralised: %s", b.String())
	}
}
