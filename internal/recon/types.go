// Package recon compares scheduled autopays, processor transactions and
// ledger postings, and reports every item that does not line up.
package recon

import (
	"fmt"
	"strings"
	"time"
)

// Cents holds money as whole cents, so sums never pick up rounding errors.
type Cents int64

func (c Cents) String() string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

// Schedule is one autopay that was due to run.
type Schedule struct {
	ID, Account, Period string
	Amount              Cents
	Due                 time.Time
}

// Txn is the final state of one payment at the processor.
type Txn struct {
	ID, SchedID, Account, Period string
	Amount                       Cents
	Status                       string // settled, pending, failed, refunded
	Date                         time.Time
}

// Post is one payment as recorded in the billing ledger.
type Post struct {
	ID, TxnID, Account, Period string
	Amount                     Cents
	Method                     string // online (went through the processor), check, cash
	Date                       time.Time
}

func (p Post) offline() bool { return p.Method != "online" }

// Kind names a type of exception.
type Kind string

const (
	DoublePayRisk     Kind = "DOUBLE_PAY_RISK"
	DuplicatePayment  Kind = "DUPLICATE_PAYMENT"
	MissedAutopay     Kind = "MISSED_AUTOPAY"
	FailedAutopay     Kind = "FAILED_AUTOPAY"
	PartiallyPaid     Kind = "PARTIALLY_PAID"
	SettledNotPosted  Kind = "SETTLED_NOT_POSTED"
	PostedNotSettled  Kind = "POSTED_NOT_SETTLED"
	DuplicatePosting  Kind = "DUPLICATE_POSTING"
	AmountMismatch    Kind = "AMOUNT_MISMATCH"
	Misposted         Kind = "MISPOSTED"
	DuplicateSchedule Kind = "DUPLICATE_SCHEDULE"
	NeedsReview       Kind = "NEEDS_REVIEW"
)

// Exception is one item for a person to look at. Nothing is changed for them.
type Exception struct {
	Kind            Kind
	Account, Period string
	Amount          Cents // the amount in question
	LedgerEffect    Cents // share of (processor total - ledger total) it explains
	Refs            []string
	Detail, Action  string
}

// Key identifies an exception when checking against an answer file.
func (e Exception) Key() string {
	return strings.Join([]string{string(e.Kind), e.Account, e.Period, e.Amount.String()}, "|")
}

// Input is everything one run needs.
type Input struct {
	Schedules []Schedule
	Txns      []Txn
	Posts     []Post
	AsOf      time.Time // autopays due after this date are not "missed" yet
	Window    int       // days either side of the due date for undated-bill matching
}

// Result is the exception list plus the control totals that prove it is complete.
type Result struct {
	Exceptions  []Exception
	Settled     Cents // processor: settled
	InTransit   Cents // processor: pending, but already posted in the ledger
	Posted      Cents // ledger: online payments
	Offline     Cents // ledger: check and cash
	Explained   Cents // sum of LedgerEffect
	Unexplained Cents // must be zero
}
