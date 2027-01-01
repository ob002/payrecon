package recon

import (
	"fmt"
	"math"
	"sort"
)

type billKey struct{ account, period string }

// payment is money received, or on its way, for one bill.
type payment struct {
	ref     string
	amount  Cents
	pending bool
}

type run struct {
	in       Input
	res      Result
	sched    map[string]Schedule    // by schedule ID
	bills    map[billKey][]Schedule // autopays per bill
	paid     map[billKey][]payment
	attempts map[billKey][]Txn // processor attempts at an autopay
	unclear  map[string]bool   // accounts holding a payment we could not place or confirm
}

// Run compares the three files. It only reads; it never changes a record.
func Run(in Input) Result {
	r := &run{in: in, sched: map[string]Schedule{}, bills: map[billKey][]Schedule{},
		paid: map[billKey][]payment{}, attempts: map[billKey][]Txn{}, unclear: map[string]bool{}}
	for _, s := range in.Schedules {
		r.sched[s.ID] = s
		k := billKey{s.Account, s.Period}
		r.bills[k] = append(r.bills[k], s)
	}
	r.checkPostings()
	r.placeOffline()
	r.checkBills()

	for _, e := range r.res.Exceptions {
		r.res.Explained += e.LedgerEffect
	}
	r.res.Unexplained = r.res.Settled + r.res.InTransit - r.res.Posted - r.res.Explained
	sort.SliceStable(r.res.Exceptions, func(i, j int) bool {
		a, b := r.res.Exceptions[i], r.res.Exceptions[j]
		if a.Kind != b.Kind {
			return rank[a.Kind] < rank[b.Kind]
		}
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.Period < b.Period
	})
	return r.res
}

func (r *run) add(e Exception) { r.res.Exceptions = append(r.res.Exceptions, e) }

// checkPostings compares each processor transaction with its ledger entries.
func (r *run) checkPostings() {
	known := map[string]bool{}
	for _, t := range r.in.Txns {
		known[t.ID] = true
	}
	posts := map[string][]Post{}
	for _, p := range r.in.Posts {
		if p.offline() {
			r.res.Offline += p.Amount
			continue
		}
		r.res.Posted += p.Amount
		if !known[p.TxnID] {
			r.unclear[p.Account] = true
			r.add(Exception{Kind: PostedNotSettled, Account: p.Account, Period: p.Period, Amount: p.Amount,
				LedgerEffect: -p.Amount, Refs: []string{p.ID},
				Detail: "Ledger shows an online payment the processor has no record of",
				Action: "Find the processor record before treating the bill as paid"})
			continue
		}
		posts[p.TxnID] = append(posts[p.TxnID], p)
	}

	for _, t := range r.in.Txns {
		key := billKey{t.Account, t.Period}
		if t.SchedID != "" {
			s, ok := r.sched[t.SchedID]
			switch {
			case !ok:
				r.review(t.Account, t.Period, t.Amount, []string{t.ID}, "Processor names an autopay that is not in the schedule file")
			case s.Account != t.Account || (t.Period != "" && t.Period != s.Period):
				r.review(t.Account, t.Period, t.Amount, []string{t.ID, s.ID}, "Processor account or period differs from the autopay it names")
			default:
				key = billKey{s.Account, s.Period}
				r.attempts[key] = append(r.attempts[key], t)
				if (t.Status == "settled" || t.Status == "pending") && t.Amount != s.Amount {
					r.add(Exception{Kind: AmountMismatch, Account: key.account, Period: key.period, Amount: abs(t.Amount - s.Amount),
						Refs:   []string{s.ID, t.ID},
						Detail: fmt.Sprintf("Autopay was scheduled for %s but the processor has %s", s.Amount, t.Amount),
						Action: "Confirm the correct amount, then refund or bill the difference"})
				}
			}
		} else if t.Period == "" && (t.Status == "settled" || t.Status == "pending") {
			r.review(t.Account, "", t.Amount, []string{t.ID}, "Processor payment does not say which bill it is for")
		}

		ps := posts[t.ID]
		refs, posted := []string{t.ID}, Cents(0)
		for _, p := range ps {
			refs, posted = append(refs, p.ID), posted+p.Amount
		}
		switch t.Status {
		case "failed", "refunded":
			if len(ps) > 0 {
				r.unclear[key.account] = true
				r.add(Exception{Kind: PostedNotSettled, Account: key.account, Period: key.period, Amount: posted, LedgerEffect: -posted, Refs: refs,
					Detail: "Ledger shows this payment, but the processor marks it " + t.Status,
					Action: "Reverse the ledger entry if the processor status is confirmed"})
			}
			continue
		case "settled":
			r.res.Settled += t.Amount
		case "pending":
			if len(ps) > 0 {
				r.res.InTransit += t.Amount
			}
		}
		r.paid[key] = append(r.paid[key], payment{t.ID, t.Amount, t.Status == "pending"})

		switch {
		case len(ps) == 0 && t.Status == "settled":
			r.add(Exception{Kind: SettledNotPosted, Account: key.account, Period: key.period, Amount: t.Amount, LedgerEffect: t.Amount, Refs: refs,
				Detail: "Processor settled this payment but the ledger has no entry",
				Action: "Post it, so the resident is not chased for a paid bill"})
		case len(ps) > 1 && posted > t.Amount:
			r.add(Exception{Kind: DuplicatePosting, Account: key.account, Period: key.period, Amount: abs(posted - t.Amount), LedgerEffect: t.Amount - posted, Refs: refs,
				Detail: fmt.Sprintf("One payment of %s was posted %d times, totalling %s", t.Amount, len(ps), posted),
				Action: "Reverse the extra ledger entries"})
		case len(ps) > 0 && posted != t.Amount:
			r.add(Exception{Kind: AmountMismatch, Account: key.account, Period: key.period, Amount: abs(posted - t.Amount), LedgerEffect: t.Amount - posted, Refs: refs,
				Detail: fmt.Sprintf("Processor has %s but the ledger has %s", t.Amount, posted),
				Action: "Correct the ledger entry"})
		}
		for _, p := range ps {
			if p.Account != key.account || (p.Period != "" && key.period != "" && p.Period != key.period) {
				r.add(Exception{Kind: Misposted, Account: key.account, Period: key.period, Amount: p.Amount, Refs: []string{t.ID, p.ID},
					Detail: fmt.Sprintf("Payment was posted to account %s, period %s", p.Account, orBlank(p.Period)),
					Action: "Move the entry to the right account and period"})
			}
		}
	}
}

// placeOffline assigns each check or cash payment to a bill. One with no
// period is matched only when exactly one autopay on the account fits.
func (r *run) placeOffline() {
	for _, p := range r.in.Posts {
		if !p.offline() {
			continue
		}
		key := billKey{p.Account, p.Period}
		if p.Period == "" {
			fits := map[billKey]bool{}
			for _, s := range r.in.Schedules {
				days := math.Abs(p.Date.Sub(s.Due).Hours() / 24)
				if s.Account == p.Account && s.Amount == p.Amount && days <= float64(r.in.Window) {
					fits[billKey{s.Account, s.Period}] = true
				}
			}
			if len(fits) != 1 {
				r.review(p.Account, "", p.Amount, []string{p.ID},
					fmt.Sprintf("%s payment has no period and fits %d bills", p.Method, len(fits)))
				continue
			}
			for k := range fits {
				key = k
			}
		}
		r.paid[key] = append(r.paid[key], payment{ref: p.ID, amount: p.Amount})
	}
}

// checkBills asks, for each bill: was it paid once, and is it safe to run the autopay?
func (r *run) checkBills() {
	for k, scheds := range r.bills {
		bill := scheds[0]
		for _, extra := range scheds[1:] {
			r.add(Exception{Kind: DuplicateSchedule, Account: k.account, Period: k.period, Amount: extra.Amount, Refs: []string{bill.ID, extra.ID},
				Detail: "Two autopays are scheduled for the same bill", Action: "Cancel one before autopays run"})
		}

		var received, incoming Cents
		var refs []string
		settledCount := 0
		for _, p := range r.paid[k] {
			refs = append(refs, p.ref)
			if p.pending {
				incoming += p.amount
			} else {
				received += p.amount
				settledCount++
			}
		}
		total := received + incoming

		ran, failed, refunded := false, false, false
		for _, t := range r.attempts[k] {
			switch t.Status {
			case "failed":
				failed = true
			case "refunded":
				refunded = true
			default:
				ran = true
			}
		}

		excess := received > bill.Amount && settledCount > 1
		if excess {
			r.add(Exception{Kind: DuplicatePayment, Account: k.account, Period: k.period, Amount: received - bill.Amount, Refs: refs,
				Detail: fmt.Sprintf("Bill of %s received %s in %d payments", bill.Amount, received, settledCount),
				Action: "Refund or credit the extra amount"})
		}

		refs = append([]string{bill.ID}, refs...)
		hold := ""
		if r.unclear[k.account] {
			hold = " First resolve the other flagged payment on this account."
		}
		switch {
		case ran:
			if incoming > 0 && total > bill.Amount && len(r.paid[k]) > 1 {
				r.add(Exception{Kind: DoublePayRisk, Account: k.account, Period: k.period, Amount: min(incoming, total-bill.Amount), Refs: refs,
					Detail: fmt.Sprintf("Bill of %s has %s received and %s still pending", bill.Amount, received, incoming),
					Action: "Void the pending payment if the processor still allows it"})
			}
		case total >= bill.Amount:
			r.add(Exception{Kind: DoublePayRisk, Account: k.account, Period: k.period, Amount: bill.Amount, Refs: refs,
				Detail: fmt.Sprintf("Autopay has not run, but %s has already been paid another way", total),
				Action: "Do NOT run this autopay"})
		case total > 0:
			r.add(Exception{Kind: PartiallyPaid, Account: k.account, Period: k.period, Amount: bill.Amount - total, Refs: refs,
				Detail: fmt.Sprintf("Bill of %s has %s paid another way, and autopay has not run", bill.Amount, total),
				Action: "Do not run the full autopay; collect only the balance." + hold})
		case refunded:
			r.add(Exception{Kind: NeedsReview, Account: k.account, Period: k.period, Amount: bill.Amount, Refs: append(refs, ids(r.attempts[k])...),
				Detail: "Autopay was refunded and nothing else has been paid", Action: "Find out why it was refunded before charging again"})
		case failed:
			r.add(Exception{Kind: FailedAutopay, Account: k.account, Period: k.period, Amount: bill.Amount, Refs: append(refs, ids(r.attempts[k])...),
				Detail: "Every autopay attempt failed and nothing else has been paid",
				Action: "Check the failure reason before retrying." + hold})
		case !bill.Due.After(r.in.AsOf):
			r.add(Exception{Kind: MissedAutopay, Account: k.account, Period: k.period, Amount: bill.Amount, Refs: refs,
				Detail: "Autopay was due " + bill.Due.Format("2006-01-02") + " and never reached the processor",
				Action: "Candidate to reschedule once." + hold})
		}
	}

	// With no scheduled autopay the bill total is unknown, so only repeats of
	// the same amount are flagged.
	for k, ps := range r.paid {
		if _, scheduled := r.bills[k]; scheduled || k.period == "" {
			continue
		}
		seen := map[Cents]string{}
		for _, p := range ps {
			if first, again := seen[p.amount]; again {
				r.add(Exception{Kind: DuplicatePayment, Account: k.account, Period: k.period, Amount: p.amount, Refs: []string{first, p.ref},
					Detail: "The same amount was paid more than once for this period",
					Action: "Check the bill, then refund or credit if it is a repeat"})
			} else {
				seen[p.amount] = p.ref
			}
		}
	}
}

func (r *run) review(acct, period string, amt Cents, refs []string, detail string) {
	r.unclear[acct] = true
	r.add(Exception{Kind: NeedsReview, Account: acct, Period: period, Amount: amt, Refs: refs,
		Detail: detail, Action: "Needs a person: the tool will not guess"})
}

func ids(ts []Txn) (out []string) {
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return
}

func abs(c Cents) Cents {
	if c < 0 {
		return -c
	}
	return c
}

func orBlank(s string) string {
	if s == "" {
		return "(blank)"
	}
	return s
}
