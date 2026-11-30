// Command ask is a developer tool: it fetches the live gopal-v2 docs and either shows
// search hits (no API key needed) or runs one real agent turn, bypassing Telegram.
//
//	go run ./cmd/ask -search "final rate"
//	ANTHROPIC_API_KEY=... go run ./cmd/ask -role client "Purchase bill me Final Rate kaise dekhte hain?"
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
	"github.com/thegamer1907/gopal-v2/bot/internal/config"
)

func main() {
	role := flag.String("role", "client", "client | admin")
	search := flag.String("search", "", "only run search_app_docs with this query")
	dir := flag.String("dir", os.TempDir()+"/gopal-ask", "where to keep the docs copy")
	verbose := flag.Bool("v", false, "log tool calls")
	flag.Parse()

	ctx := context.Background()
	idx, err := appdocs.Fetch(ctx, &http.Client{Timeout: 2 * time.Minute}, config.DefaultTarball, *dir)
	if err != nil {
		fail(err)
	}
	fmt.Fprintf(os.Stderr, "docs: %d files, digest %d bytes\n", idx.FileCount(), len(idx.Digest()))

	if *search != "" {
		out, _ := json.MarshalIndent(idx.Search(*search, "all", 10), "", "  ")
		fmt.Println(string(out))
		return
	}
	q := strings.Join(flag.Args(), " ")
	key := os.Getenv("ANTHROPIC_API_KEY")
	if q == "" || key == "" {
		fail(fmt.Errorf("need a question and ANTHROPIC_API_KEY (or use -search)"))
	}
	lvl := slog.LevelWarn
	if *verbose {
		lvl = slog.LevelDebug
	}
	a := &agent.Agent{
		LLM:   agent.SDKClient{C: anthropic.NewClient(option.WithAPIKey(key))},
		Docs:  func() *appdocs.Index { return idx },
		Model: config.DefaultModel, MaxIterations: 8,
		Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})),
	}
	start := time.Now()
	res, err := a.Respond(ctx, agent.Turn{UserRole: *role, History: []agent.HistMsg{{Role: "user", Text: q}}, Now: time.Now()})
	if err != nil {
		fail(err)
	}
	fmt.Println(res.Reply.Text)
	for _, n := range res.AdminNotes {
		fmt.Println("  [note to admin] " + n)
	}
	var cost float64
	for _, u := range res.Usage {
		cost += u.CostUSD
		fmt.Fprintf(os.Stderr, "  call: in=%d out=%d cache_read=%d cache_write=%d $%.4f\n", u.InputTokens, u.OutputTokens, u.CacheRead, u.CacheWrite, u.CostUSD)
	}
	fmt.Fprintf(os.Stderr, "iterations=%d time=%s cost≈$%.4f\n", res.Iterations, time.Since(start).Round(time.Millisecond), cost)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "ask:", err)
	os.Exit(1)
}
