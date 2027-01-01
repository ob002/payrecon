// Command payrecon compares scheduled autopays, processor transactions and
// ledger postings, and lists every item that needs a person.
//
// Exit codes: 0 clean, 1 exceptions found, 2 bad input, 3 answer file not matched.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ob002/payrecon/internal/recon"
)

func main() { os.Exit(run()) }

func run() int {
	dir := flag.String("dir", "", "folder holding scheduled.csv, processor.csv and posted.csv")
	out := flag.String("out", "payrecon-out", "folder for exceptions.csv and summary.txt")
	asOf := flag.String("as-of", time.Now().Format(time.DateOnly), "autopays due after this date are not counted as missed")
	window := flag.Int("window", 14, "days either side of the due date when matching a check with no period")
	expect := flag.String("expect", "", "answer file: pass only if every exception matches it exactly")
	flag.Parse()

	if *dir == "" || flag.NArg() > 0 || *window < 0 {
		flag.Usage()
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(os.Stderr, "error:", err); return 2 }

	in := recon.Input{Window: *window}
	var err error
	if in.AsOf, err = time.Parse(time.DateOnly, *asOf); err != nil {
		return fail(fmt.Errorf("-as-of must be YYYY-MM-DD"))
	}
	if in.Schedules, err = recon.LoadFile(filepath.Join(*dir, "scheduled.csv"), recon.LoadSchedules); err != nil {
		return fail(err)
	}
	if in.Txns, err = recon.LoadFile(filepath.Join(*dir, "processor.csv"), recon.LoadTxns); err != nil {
		return fail(err)
	}
	if in.Posts, err = recon.LoadFile(filepath.Join(*dir, "posted.csv"), recon.LoadPosts); err != nil {
		return fail(err)
	}

	res := recon.Run(in)
	if err := write(*out, in, res); err != nil {
		return fail(err)
	}
	recon.WriteSummary(os.Stdout, in, res)
	fmt.Printf("\nWork list: %s\n", filepath.Join(*out, "exceptions.csv"))

	if res.Unexplained != 0 {
		return fail(fmt.Errorf("control totals do not tie out; do not rely on this run"))
	}
	if *expect != "" {
		want, err := recon.LoadFile(*expect, recon.LoadExpected)
		if err != nil {
			return fail(err)
		}
		missed, extra := recon.Compare(want, res.Exceptions)
		for _, k := range missed {
			fmt.Println("MISSED ", k)
		}
		for _, k := range extra {
			fmt.Println("EXTRA  ", k)
		}
		if len(missed)+len(extra) > 0 {
			fmt.Printf("ACCEPTANCE: FAIL (%d missed, %d extra)\n", len(missed), len(extra))
			return 3
		}
		fmt.Printf("ACCEPTANCE: PASS (%d of %d exceptions matched, 0 extra)\n", len(res.Exceptions), len(res.Exceptions))
		return 0
	}
	if len(res.Exceptions) > 0 {
		return 1
	}
	return 0
}

func write(dir string, in recon.Input, res recon.Result) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "exceptions.csv"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := recon.WriteCSV(f, res.Exceptions); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	s, err := os.OpenFile(filepath.Join(dir, "summary.txt"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	recon.WriteSummary(s, in, res)
	return s.Close()
}
