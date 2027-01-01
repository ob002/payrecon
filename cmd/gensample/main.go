// Command gensample writes made-up billing files with known problems planted
// in them, plus an answer file listing those problems. No real data is used.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
)

const period = "2026-12"

type gen struct {
	rng                                  *rand.Rand
	accounts, txns, posts                int
	scheduled, processor, posted, answer [][]string
}

func money(c int) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

func (g *gen) account() string { g.accounts++; return fmt.Sprintf("ACCT-%05d", g.accounts) }

func (g *gen) sched(acct, per string, amt int) string {
	id := fmt.Sprintf("S%05d", len(g.scheduled))
	due := fmt.Sprintf("2026-12-%02d", 26+g.rng.Intn(6))
	g.scheduled = append(g.scheduled, []string{id, acct, per, money(amt), due})
	return id
}

func (g *gen) txn(sched, acct string, amt int, status string) string {
	g.txns++
	id := fmt.Sprintf("T%05d", g.txns)
	g.processor = append(g.processor, []string{id, sched, acct, period, money(amt), status, "2026-12-30"})
	return id
}

func (g *gen) post(txn, acct, per string, amt int, method string) {
	g.posts++
	g.posted = append(g.posted, []string{fmt.Sprintf("P%05d", g.posts), txn, acct, per, money(amt), method, "2026-12-31"})
}

func (g *gen) expect(kind, acct, per string, amt int) {
	g.answer = append(g.answer, []string{kind, acct, per, money(amt)})
}

func main() {
	dir := flag.String("dir", "testdata/sample", "where to write the files")
	n := flag.Int("accounts", 500, "number of accounts (at least 100)")
	seed := flag.Int64("seed", 1, "same seed, same files")
	flag.Parse()
	if *n < 100 {
		fmt.Fprintln(os.Stderr, "error: -accounts must be at least 100")
		os.Exit(2)
	}

	g := &gen{rng: rand.New(rand.NewSource(*seed)),
		scheduled: [][]string{{"sched_id", "account", "period", "amount", "due_date"}},
		processor: [][]string{{"txn_id", "sched_id", "account", "period", "amount", "status", "date"}},
		posted:    [][]string{{"post_id", "txn_id", "account", "period", "amount", "method", "date"}},
		answer:    [][]string{{"kind", "account", "period", "amount"}},
	}

	// Each entry plants one situation; the last ones look odd but are correct.
	type plant struct {
		times int
		do    func(acct string, amt int)
	}
	plants := []plant{
		{12, func(a string, amt int) { // paid by check, autopay still waiting to run
			g.sched(a, period, amt)
			g.post("", a, period, amt, "check")
			g.expect("DOUBLE_PAY_RISK", a, period, amt)
		}},
		{5, func(a string, amt int) { // same, but the clerk left the period blank
			g.sched(a, period, amt)
			g.post("", a, "", amt, "check")
			g.expect("DOUBLE_PAY_RISK", a, period, amt)
		}},
		{4, func(a string, amt int) { // autopay settled and a check arrived too
			g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), a, period, amt, "online")
			g.post("", a, period, amt, "check")
			g.expect("DUPLICATE_PAYMENT", a, period, amt)
		}},
		{14, func(a string, amt int) { // autopay never reached the processor
			g.sched(a, period, amt)
			g.expect("MISSED_AUTOPAY", a, period, amt)
		}},
		{5, func(a string, amt int) {
			g.txn(g.sched(a, period, amt), a, amt, "failed")
			g.expect("FAILED_AUTOPAY", a, period, amt)
		}},
		{3, func(a string, amt int) {
			g.sched(a, period, amt)
			g.post("", a, period, amt-1000, "cash")
			g.expect("PARTIALLY_PAID", a, period, 1000)
		}},
		{4, func(a string, amt int) {
			g.txn(g.sched(a, period, amt), a, amt, "settled")
			g.expect("SETTLED_NOT_POSTED", a, period, amt)
		}},
		{2, func(a string, amt int) {
			g.post(g.txn(g.sched(a, period, amt), a, amt, "failed"), a, period, amt, "online")
			g.expect("POSTED_NOT_SETTLED", a, period, amt)
			g.expect("FAILED_AUTOPAY", a, period, amt)
		}},
		{3, func(a string, amt int) {
			t := g.txn(g.sched(a, period, amt), a, amt, "settled")
			g.post(t, a, period, amt, "online")
			g.post(t, a, period, amt, "online")
			g.expect("DUPLICATE_POSTING", a, period, amt)
		}},
		{3, func(a string, amt int) {
			g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), a, period, amt+90, "online")
			g.expect("AMOUNT_MISMATCH", a, period, 90)
		}},
		{2, func(a string, amt int) {
			g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), "ACCT-99999", period, amt, "online")
			g.expect("MISPOSTED", a, period, amt)
		}},
		{2, func(a string, amt int) {
			g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), a, period, amt, "online")
			g.sched(a, period, amt)
			g.expect("DUPLICATE_SCHEDULE", a, period, amt)
		}},
		{3, func(a string, amt int) { // a check that fits no bill
			g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), a, period, amt, "online")
			g.post("", a, "", amt+700, "check")
			g.expect("NEEDS_REVIEW", a, "", amt+700)
		}},
		// Correct, though they look odd: none may be flagged.
		{8, func(a string, amt int) { // failed once, then worked
			s := g.sched(a, period, amt)
			g.txn(s, a, amt, "failed")
			g.post(g.txn(s, a, amt, "settled"), a, period, amt, "online")
		}},
		{8, func(a string, amt int) { // posted at once, still settling
			g.post(g.txn(g.sched(a, period, amt), a, amt, "pending"), a, period, amt, "online")
		}},
		{8, func(a string, amt int) { // no autopay, one card payment
			g.post(g.txn("", a, amt, "settled"), a, period, amt, "online")
		}},
	}
	for _, p := range plants {
		for i := 0; i < p.times; i++ {
			p.do(g.account(), 2500+g.rng.Intn(20000))
		}
	}
	for g.accounts < *n { // everyone else: autopay ran once and was posted once
		a, amt := g.account(), 2500+g.rng.Intn(20000)
		g.post(g.txn(g.sched(a, period, amt), a, amt, "settled"), a, period, amt, "online")
	}

	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	for name, rows := range map[string][][]string{"scheduled.csv": g.scheduled, "processor.csv": g.processor, "posted.csv": g.posted, "expected.csv": g.answer} {
		body := rows[1:]
		if name != "expected.csv" { // mix problems in with normal rows
			g2 := rand.New(rand.NewSource(*seed))
			g2.Shuffle(len(body), func(i, j int) { body[i], body[j] = body[j], body[i] })
		}
		if err := save(filepath.Join(*dir, name), rows); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	}
	fmt.Printf("Wrote %d accounts and %d planted exceptions to %s\n", g.accounts, len(g.answer)-1, *dir)
}

func save(path string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.WriteAll(rows); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
