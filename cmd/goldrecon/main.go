// Command goldrecon reconciles gold trade-in and gold-bar transaction ledgers
// against configurable daily prices, loss rates, work fees and tax rates.
//
// Usage:
//
//	goldrecon run      -i ledger.tsv -c config.json -s state.json -o out/
//	goldrecon report   -i ledger.tsv -c config.json -s state.json -o out/
//	goldrecon config-check -c config.json
//
// Input may be a file path or "-" / omitted for standard input. The "run"
// command is idempotent: re-running it does not re-enter already-settled
// orders, and it resumes automatically from the persisted state after an
// interruption. Exit codes: 0 all clear, 1 exceptions present, 2 cannot
// process / interrupted.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/goldrecon/goldrecon/internal/config"
	"github.com/goldrecon/goldrecon/internal/recon"
	"github.com/goldrecon/goldrecon/internal/record"
	"github.com/goldrecon/goldrecon/internal/state"
)

const (
	exitOK = 0
	exitEx = 1
	exitF  = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage(os.Stdout)
		return exitOK
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(os.Stdout)
		return exitOK
	case "run":
		return cmdRun(args[1:])
	case "report":
		return cmdReport(args[1:])
	case "config-check":
		return cmdConfigCheck(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		usage(os.Stderr)
		return exitF
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `goldrecon - gold trade-in & gold-bar reconciliation

Commands:
  run            Settle a ledger, persist progress and write reports.
                 Idempotent and resumable; use --reset to start over.
  report         Rebuild the report from the ledger and persisted state
                 without settling anything new.
  config-check   Validate a configuration file.

Common flags:
  -i, --input FILE      Ledger file or "-" for stdin (run/report)
  -c, --config FILE     Configuration JSON (required)
  -s, --state FILE      State file path (run/report)
  -o, --out DIR         Output directory for reports (run/report)
      --concurrency N   Parallel settlement workers (run, default 1)
      --reset           Discard persisted state before running (run)

Exit codes:
  0  processed, no exceptions
  1  processed, exceptions present
  2  cannot process / interrupted`)
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var in, cfgPath, statePath, outDir string
	var concurrency int
	var reset bool
	fs.StringVar(&in, "input", "-", "ledger file or '-' for stdin")
	fs.StringVar(&in, "i", "-", "shorthand for -input")
	fs.StringVar(&cfgPath, "config", "", "configuration JSON")
	fs.StringVar(&cfgPath, "c", "", "shorthand for -config")
	fs.StringVar(&statePath, "state", "state.json", "state file")
	fs.StringVar(&statePath, "s", "state.json", "shorthand for -state")
	fs.StringVar(&outDir, "out", "out", "output directory")
	fs.StringVar(&outDir, "o", "out", "shorthand for -out")
	fs.IntVar(&concurrency, "concurrency", 1, "parallel settlement workers")
	fs.BoolVar(&reset, "reset", false, "discard persisted state before running")
	if err := fs.Parse(args); err != nil {
		return exitF
	}
	if cfgPath == "" {
		fmt.Fprintln(os.Stderr, "run: -config is required")
		return exitF
	}

	cfg, code := loadConfig(cfgPath)
	if code != exitOK {
		return code
	}

	data, inName, code := readInput(in)
	if code != exitOK {
		return code
	}
	hash := sha256hex(data)

	st, err := state.Load(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run: state: %v\n", err)
		return exitF
	}
	if reset {
		if err := st.Reset(); err != nil {
			fmt.Fprintf(os.Stderr, "run: reset: %v\n", err)
			return exitF
		}
	}
	if err := st.SetRun(hash, inName, hash); err != nil {
		fmt.Fprintf(os.Stderr, "run: state: %v\n", err)
		return exitF
	}

	recs, perrs, err := record.Parse(bytes.NewReader(data))
	if err != nil {
		fmt.Fprintf(os.Stderr, "run: parse: %v\n", err)
		return exitF
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rep, rerr := recon.Reconcile(ctx, recs, perrs, cfg, st, recon.Options{
		Concurrency: concurrency, InputFile: inName, InputHash: hash,
	})

	interrupted := errors.Is(rerr, context.Canceled) || errors.Is(rerr, context.DeadlineExceeded)

	if interrupted {
		_ = st.SetStatus(state.StatusInterrupted)
		if rep != nil {
			_ = recon.WriteReport(outDir, rep)
		}
		fmt.Fprintln(os.Stderr, "run: interrupted; re-run to resume from the saved state")
		return exitF
	}
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "run: %v\n", rerr)
		return exitF
	}

	_ = st.SetStatus(state.StatusCompleted)
	if err := recon.WriteReport(outDir, rep); err != nil {
		fmt.Fprintf(os.Stderr, "run: write report: %v\n", err)
		return exitF
	}
	fmt.Println(recon.SummaryText(rep))
	return int(recon.ExitCodeFor(rep))
}

func cmdReport(args []string) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	var in, cfgPath, statePath, outDir string
	fs.StringVar(&in, "input", "-", "ledger file or '-' for stdin")
	fs.StringVar(&in, "i", "-", "shorthand for -input")
	fs.StringVar(&cfgPath, "config", "", "configuration JSON")
	fs.StringVar(&cfgPath, "c", "", "shorthand for -config")
	fs.StringVar(&statePath, "state", "state.json", "state file")
	fs.StringVar(&statePath, "s", "state.json", "shorthand for -state")
	fs.StringVar(&outDir, "out", "out", "output directory")
	fs.StringVar(&outDir, "o", "out", "shorthand for -out")
	if err := fs.Parse(args); err != nil {
		return exitF
	}
	if cfgPath == "" {
		fmt.Fprintln(os.Stderr, "report: -config is required")
		return exitF
	}

	cfg, code := loadConfig(cfgPath)
	if code != exitOK {
		return code
	}
	data, inName, code := readInput(in)
	if code != exitOK {
		return code
	}
	st, err := state.Load(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "report: state: %v\n", err)
		return exitF
	}
	recs, perrs, err := record.Parse(bytes.NewReader(data))
	if err != nil {
		fmt.Fprintf(os.Stderr, "report: parse: %v\n", err)
		return exitF
	}
	rep, rerr := recon.Reconcile(context.Background(), recs, perrs, cfg, st, recon.Options{
		ReadOnly: true, InputFile: inName, InputHash: sha256hex(data),
	})
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "report: %v\n", rerr)
		return exitF
	}
	if err := recon.WriteReport(outDir, rep); err != nil {
		fmt.Fprintf(os.Stderr, "report: write: %v\n", err)
		return exitF
	}
	fmt.Println(recon.SummaryText(rep))
	return int(recon.ExitCodeFor(rep))
}

func cmdConfigCheck(args []string) int {
	fs := flag.NewFlagSet("config-check", flag.ContinueOnError)
	var cfgPath string
	fs.StringVar(&cfgPath, "config", "", "configuration JSON")
	fs.StringVar(&cfgPath, "c", "", "shorthand for -config")
	if err := fs.Parse(args); err != nil {
		return exitF
	}
	if cfgPath == "" {
		fmt.Fprintln(os.Stderr, "config-check: -config is required")
		return exitF
	}
	if _, err := config.Load(cfgPath); err != nil {
		fmt.Fprintf(os.Stderr, "config-check: %v\n", err)
		return exitF
	}
	fmt.Printf("config %s: OK\n", filepath.Base(cfgPath))
	return exitOK
}

func loadConfig(path string) (*config.Config, int) {
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return nil, exitF
	}
	return cfg, exitOK
}

func readInput(in string) ([]byte, string, int) {
	if in == "" || in == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
			return nil, "", exitF
		}
		return data, "<stdin>", exitOK
	}
	data, err := os.ReadFile(in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read %s: %v\n", in, err)
		return nil, "", exitF
	}
	return data, in, exitOK
}

func sha256hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
