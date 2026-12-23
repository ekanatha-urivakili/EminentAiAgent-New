// Command agent runs an EminentAI agent against a directory, using native Ollama or a cloud model API.
//
//	go run ./cmd/agent -list
//	go run ./cmd/agent -agent code-reviewer "review internal/policy for bugs"
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/llm"
	"github.com/eminentai/eminentai-local/internal/webtools"
	"github.com/eminentai/eminentai-local/internal/workspace"
)

const owner = "cli"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := config.Load()
	agentID := flag.String("agent", "explorer", "agent to run (see -list)")
	dir := flag.String("workspace", ".", "directory the agent may read, and write with your approval")
	model := flag.String("model", cfg.DefaultModel, "Ollama model, or provider/model when that provider's API key is set")
	list := flag.Bool("list", false, "list available agents")
	flag.Parse()

	if *list {
		for _, d := range agents.Catalog() {
			fmt.Printf("%-17s %s\n", d.ID, d.Description)
		}
		return nil
	}
	goal := strings.Join(flag.Args(), " ")
	if goal == "" {
		return fmt.Errorf("a goal is required, for example: agent -agent explorer \"where is auth handled?\"")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cfg.DefaultModel = *model
	client, err := llm.New(cfg)
	if err != nil {
		return err
	}
	healthCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.Health(healthCtx); err != nil {
		var apiErr *llm.Error
		if errors.As(err, &apiErr) {
			return fmt.Errorf("%s is not ready: %s", client.Backend(), apiErr.UserMessage())
		}
		return fmt.Errorf("%s is not ready: %w", client.Backend(), err)
	}
	sb, err := workspace.NewSandbox(*dir)
	if err != nil {
		return err
	}
	defer sb.Close()

	printStep := func(_, _ string, st agent.StepRecord, _ bool) {
		fmt.Fprintf(os.Stderr, "[%d] %s %s (%s)\n", st.Seq, st.Tool, preview(string(st.Args), 160), st.Decision)
		if strings.HasPrefix(st.Result, "Tool error:") {
			fmt.Fprintln(os.Stderr, "    "+preview(st.Result, 200))
		}
	}
	mgr := agents.NewManager(client, *model, admission.NewController(cfg.MaxQueueDepth),
		workspace.Local{Sandbox: sb}, webtools.Fetch, printStep)
	defer mgr.Shutdown()

	view, err := mgr.Start(owner, *agentID, goal, "")
	if err != nil {
		return err
	}
	lines := readLines(os.Stdin)
	asked := ""
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if view, err = mgr.Get(owner, view.ID); err != nil {
			return err
		}
		switch view.State {
		case agent.StateDone:
			fmt.Println(printable(view.FinalAnswer))
			return nil
		case agent.StateHalted:
			return fmt.Errorf("agent halted: %s", view.HaltReason)
		case agent.StateAwaitingApproval:
			p := view.PendingApproval
			if p == nil || p.StepID == asked {
				continue
			}
			asked = p.StepID
			discardTyped(lines) // an answer typed for an earlier prompt must not approve this action
			fmt.Fprintf(os.Stderr, "\nApprove %s?\n%s\nReason: %s\n[y/N] ", p.Tool, printable(string(p.Args)), p.Reason)
			answer := "" // a closed stdin counts as a rejection
			select {
			case answer = <-lines:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(p.ExpiresAt)):
				fmt.Fprintln(os.Stderr, "approval expired")
				continue
			}
			ok := strings.EqualFold(strings.TrimSpace(answer), "y")
			if err := mgr.Decide(owner, view.ID, p.StepID, p.ActionDigest, ok); err != nil {
				fmt.Fprintln(os.Stderr, "decision not applied:", err)
			}
		}
	}
}

// readLines delivers lines from r as they are typed. It keeps only the latest unread line instead
// of blocking, so everything typed before a prompt is already in the channel for discardTyped.
func readLines(r io.Reader) <-chan string {
	ch := make(chan string, 1)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			select {
			case <-ch:
			default:
			}
			ch <- sc.Text()
		}
	}()
	return ch
}

// discardTyped drops a line that was entered before the current prompt was shown.
func discardTyped(lines <-chan string) {
	select {
	case <-lines:
	default:
	}
}

// printable neutralizes terminal escape sequences, so model output cannot disguise what an
// approval prompt is asking for.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || strconv.IsPrint(r) {
			return r
		}
		return '\uFFFD'
	}, s)
}

func preview(s string, n int) string {
	s = strings.ReplaceAll(printable(s), "\n", " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
