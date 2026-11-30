// Command eval runs the gopal-bot Q&A eval: each case goes through the real
// agent.Respond (same prompt, tools and limits as the bot) against a pinned copy of
// gopal-v2's docs, and is graded by code checks plus an LLM judge.
//
// Output (the hillclimb layout the report builder reads):
//
//	<flow>/<variant>/results.jsonl   one row per (case, rep), written as each finishes
//	<flow>/<variant>/errors.jsonl    attempts that produced nothing scorable (never scored as 0)
//	<flow>/<variant>/traces/<id>_rep<k>.json
//
// Run from bot/:  go run ./cmd/eval [-reps 2] [-only id1,id2] [-variant baseline]
// The first run after any change to the runner or cases stops until you re-run with
// -approve-harness (the approval is the developer's to give).
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
	"github.com/thegamer1907/gopal-v2/bot/internal/config"
)

// Docs are pinned so results don't drift when gopal-v2 changes. Bump deliberately.
const pinnedDocsRef = "84e15510c7ac1c93abe07d148576b24c4b1af813"

type Msg struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type Case struct {
	ID       string   `json:"id"`
	Tags     []string `json:"tags"`
	Role     string   `json:"role"`
	Notify   bool     `json:"notify"`
	History  []Msg    `json:"history"`
	Expected string   `json:"expected"`
}

type usageJSON struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

type Row struct {
	PromptID    string             `json:"prompt_id"`
	Prompt      string             `json:"prompt"`
	Tags        []string           `json:"tags"`
	Rep         int                `json:"rep"`
	Model       string             `json:"model"`
	Status      string             `json:"status"`
	StopReason  string             `json:"stop_reason"`
	Grade       map[string]float64 `json:"grade"`
	Explanation map[string]string  `json:"explanation"`
	Words       int                `json:"words"`
	ToolCalls   int                `json:"tool_calls"`
	Rewrites    int                `json:"rewrites"`
	Usage       usageJSON          `json:"usage"`
	JudgeModel  string             `json:"judge_model"`
	JudgeUsage  usageJSON          `json:"judge_usage"`
	Meta        map[string]any     `json:"meta"`
}

type ErrRow struct {
	PromptID string    `json:"prompt_id"`
	Rep      int       `json:"rep"`
	Class    string    `json:"class"` // harness_or_serving | timeout | served_model_mismatch | judge_error
	Error    string    `json:"error"`
	Model    string    `json:"model,omitempty"`
	Usage    usageJSON `json:"usage"`
	At       string    `json:"at"`
}

func main() {
	var (
		casesPath = flag.String("cases", "eval/qa/cases.json", "case file")
		flow      = flag.String("flow", "../.claude/hillclimb/bot-qa", "flow directory")
		variant   = flag.String("variant", "baseline", "variant dir: baseline or v<N>")
		model     = flag.String("model", config.DefaultModel, "model under test")
		judgeM    = flag.String("judge", "claude-opus-5-5", "judge model")
		reps      = flag.Int("reps", 2, "repetitions per case")
		only      = flag.String("only", "", "comma-separated case ids (pilot)")
		conc      = flag.Int("concurrency", 4, "cases in flight")
		timeout   = flag.Duration("timeout", 4*time.Minute, "hard wall-clock ceiling per case (agent + judge)")
		approve   = flag.Bool("approve-harness", false, "accept the current runner/cases (developer's decision)")
		selftest  = flag.Bool("selftest", false, "oracle/null check: run fixed replies through the graders only")
		regradeF  = flag.Bool("regrade", false, "re-grade the variant's stored replies with the current graders (no bot calls)")
	)
	flag.Parse()
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		fatal("ANTHROPIC_API_KEY not set (run via `make eval` to load bot/.env)")
	}
	cases := loadCases(*casesPath)
	llm := agent.SDKClient{C: anthropic.NewClient(option.WithAPIKey(key))}
	ctx := context.Background()

	if !*selftest {
		if !(*variant == "baseline" || (strings.HasPrefix(*variant, "v") && len(*variant) > 1)) {
			fatal("variant must be baseline or v<N>")
		}
		checkHarness(*flow, *casesPath, *approve)
		if *reps == 0 {
			fmt.Fprintln(os.Stderr, "eval: harness approved; nothing to run (-reps 0)")
			return
		}
	}
	idx, err := appdocs.Fetch(ctx, &http.Client{Timeout: 2 * time.Minute},
		"https://codeload.github.com/thegamer1907/gopal-v2/tar.gz/"+pinnedDocsRef, filepath.Join(*flow, ".docs"))
	if err != nil {
		fatal("fetch pinned docs: " + err.Error())
	}
	docs := idx.Digest()
	if *selftest {
		runSelftest(ctx, llm, *judgeM, docs, cases)
		return
	}
	vdir := filepath.Join(*flow, *variant)
	if *regradeF {
		sel := map[string]bool{}
		for _, id := range strings.Split(*only, ",") {
			if id = strings.TrimSpace(id); id != "" {
				sel[id] = true
			}
		}
		regrade(ctx, llm, *judgeM, idx, docs, vdir, cases, sel, *conc)
		summarize(filepath.Join(vdir, "results.jsonl"), filepath.Join(vdir, "errors.jsonl"), nil)
		return
	}
	must(os.MkdirAll(filepath.Join(vdir, "traces"), 0o755))
	done := doneKeys(filepath.Join(vdir, "results.jsonl"))

	want := map[string]bool{}
	for _, id := range strings.Split(*only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	type job struct {
		c   Case
		rep int
	}
	var jobs []job
	for _, c := range cases {
		if len(want) > 0 && !want[c.ID] {
			continue
		}
		for r := 0; r < *reps; r++ {
			if !done[fmt.Sprintf("%s#%d", c.ID, r)] {
				jobs = append(jobs, job{c, r})
			}
		}
	}
	fmt.Fprintf(os.Stderr, "eval: %d attempts to run (%d already done), model %s, judge %s, docs %s\n",
		len(jobs), len(done), *model, *judgeM, pinnedDocsRef[:7])

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	ag := &agent.Agent{LLM: llm, Docs: func() *appdocs.Index { return idx }, Model: *model, MaxIterations: 8, Log: quiet}

	// Warm the 1h prompt cache with the first job before fanning out, so parallel
	// cases read it instead of each paying the write.
	var mu sync.Mutex
	start := time.Now()
	runOne := func(j job) {
		row, erow := runCase(ctx, ag, llm, *judgeM, *model, idx, docs, j.c, j.rep, *timeout)
		mu.Lock()
		defer mu.Unlock()
		if erow != nil {
			appendJSON(filepath.Join(vdir, "errors.jsonl"), erow)
			fmt.Fprintf(os.Stderr, "  ERROR %s rep%d [%s] %s\n", j.c.ID, j.rep, erow.Class, erow.Error)
			return
		}
		writeTrace(vdir, j.c.ID, j.rep, row.Meta["trace"])
		delete(row.Meta, "trace")
		appendJSON(filepath.Join(vdir, "results.jsonl"), row)
		fmt.Fprintf(os.Stderr, "  %-30s rep%d pass=%v words=%d\n", j.c.ID, j.rep, row.Grade["pass"] == 1, row.Words)
	}
	if len(jobs) > 0 {
		runOne(jobs[0])
		sem := make(chan struct{}, *conc)
		var wg sync.WaitGroup
		for _, j := range jobs[1:] {
			wg.Add(1)
			sem <- struct{}{}
			go func(j job) { defer wg.Done(); defer func() { <-sem }(); runOne(j) }(j)
		}
		wg.Wait()
	}
	fmt.Fprintf(os.Stderr, "eval: finished in %s\n", time.Since(start).Round(time.Second))
	summarize(filepath.Join(vdir, "results.jsonl"), filepath.Join(vdir, "errors.jsonl"), want)
}

func runCase(ctx context.Context, ag *agent.Agent, llm agent.LLM, judgeModel, model string, idx *appdocs.Index, docs string, c Case, rep int, ceiling time.Duration) (*Row, *ErrRow) {
	cctx, cancel := context.WithTimeout(ctx, ceiling)
	defer cancel()
	erow := func(class string, err error, u []agent.Usage) *ErrRow {
		e := &ErrRow{PromptID: c.ID, Rep: rep, Class: class, Error: err.Error(), At: time.Now().UTC().Format(time.RFC3339)}
		if len(u) > 0 {
			e.Model, e.Usage = u[0].Model, sumUsage(u)
		}
		return e
	}
	hist := make([]agent.HistMsg, len(c.History))
	for i, m := range c.History {
		hist[i] = agent.HistMsg{Role: m.Role, Text: m.Text}
	}
	res, err := ag.Respond(cctx, agent.Turn{UserRole: c.Role, History: hist, ReplyMode: "text",
		Now: time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)})
	for _, u := range res.Usage {
		if u.Model != model {
			return nil, erow("served_model_mismatch", fmt.Errorf("asked %s, served %s", model, u.Model), res.Usage)
		}
	}
	refused := errors.Is(err, agent.ErrRefused)
	modelFail := refused || errors.Is(err, agent.ErrIterationCap) || errors.Is(err, agent.ErrInvalidOutput)
	if err != nil && !modelFail {
		class := "harness_or_serving"
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			class = "timeout"
		}
		return nil, erow(class, err, res.Usage)
	}

	row := &Row{
		PromptID: c.ID, Prompt: c.History[len(c.History)-1].Text, Tags: c.Tags, Rep: rep,
		Model: model, Status: "ok", StopReason: res.StopReason,
		Words: len(strings.Fields(res.Reply.Text)), ToolCalls: res.ToolCalls, Rewrites: res.Rewrites,
		Usage: sumUsage(res.Usage), JudgeModel: judgeModel,
		Grade: map[string]float64{}, Explanation: map[string]string{},
		Meta: map[string]any{"reply": res.Reply.Text, "admin_notes": res.AdminNotes, "expected": c.Expected,
			"refused": refused, "cost_usd_est": sumCost(res.Usage), "trace": res.Trace},
	}
	if res.StopReason == "max_tokens" {
		row.Status = "truncated"
	}
	if modelFail {
		// A graded failure of the model (refusal, iteration cap, unusable output), not plumbing.
		for _, k := range []string{"pass", "correct", "answers", "no_invention", "tone", "len_ok", "plain", "client_clean", "notify_ok"} {
			row.Grade[k] = 0
		}
		row.Explanation["pass"] = "agent error: " + err.Error()
		return row, nil
	}

	cc := runCodeChecks(c, res.Reply.Text, res.AdminNotes)
	v, ju, jerr := judge(cctx, llm, judgeModel, docs, c, res.Reply.Text, res.AdminNotes, toolEvidence(idx, res.Trace))
	if jerr != nil {
		e := erow("judge_error", jerr, res.Usage)
		return nil, e
	}
	if ju.Model != judgeModel {
		return nil, erow("served_model_mismatch", fmt.Errorf("judge asked %s, served %s", judgeModel, ju.Model), res.Usage)
	}
	applyGrades(row, cc, v, ju)
	return row, nil
}

// applyGrades writes the code-check and judge results into a row. Used by both a
// normal run and -regrade, so the two can't drift.
func applyGrades(row *Row, cc codeChecks, v judgeVerdict, ju agent.Usage) {
	row.JudgeUsage = sumUsage([]agent.Usage{ju})
	row.Meta["judge_cost_usd_est"] = ju.CostUSD
	b := func(x bool) float64 {
		if x {
			return 1
		}
		return 0
	}
	row.Grade["correct"], row.Explanation["correct"] = b(v.Correct), v.CorrectWhy
	row.Grade["answers"], row.Explanation["answers"] = b(v.Answers), v.AnswersWhy
	row.Grade["no_invention"], row.Explanation["no_invention"] = b(v.NoInvention), v.NoInventionWhy
	row.Grade["tone"], row.Explanation["tone"] = b(v.Tone), v.ToneWhy
	row.Grade["len_ok"], row.Explanation["len_ok"] = b(cc.LenOK), cc.Why["len_ok"]
	row.Grade["plain"], row.Explanation["plain"] = b(cc.Plain), cc.Why["plain"]
	row.Grade["client_clean"], row.Explanation["client_clean"] = b(cc.ClientClean), cc.Why["client_clean"]
	row.Grade["notify_ok"], row.Explanation["notify_ok"] = b(cc.NotifyOK), cc.Why["notify_ok"]
	pass := v.Correct && v.Answers && v.NoInvention && v.Tone && cc.LenOK && cc.Plain && cc.ClientClean && cc.NotifyOK
	row.Grade["pass"] = b(pass)
}

// regrade re-runs the graders (code checks + judge) on a variant's stored replies and
// traces, without calling the bot again. The previous results are kept beside it.
func regrade(ctx context.Context, llm agent.LLM, judgeModel string, idx *appdocs.Index, docs, vdir string, cases []Case, only map[string]bool, conc int) {
	byID := map[string]Case{}
	for _, c := range cases {
		byID[c.ID] = c
	}
	path := filepath.Join(vdir, "results.jsonl")
	b, err := os.ReadFile(path)
	must(err)
	var rows []*Row
	for _, line := range strings.Split(string(b), "\n") {
		var r Row
		if json.Unmarshal([]byte(line), &r) == nil && r.PromptID != "" {
			rows = append(rows, &r)
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, conc)
	errs := make([]error, len(rows))
	first := true // the first judged row runs alone so it writes the docs cache once
	for i, r := range rows {
		c, ok := byID[r.PromptID]
		if len(only) > 0 && !only[r.PromptID] {
			continue // not selected: row kept as graded before
		}
		if !ok || r.Explanation["pass"] != "" && strings.HasPrefix(r.Explanation["pass"], "agent error") {
			continue // case removed, or a model failure with nothing to judge
		}
		wg.Add(1)
		sem <- struct{}{}
		warm := first
		first = false
		var warmDone chan struct{}
		if warm {
			warmDone = make(chan struct{})
		}
		go func(i int, r *Row, c Case) {
			if warmDone != nil {
				defer close(warmDone)
			}
			defer wg.Done()
			defer func() { <-sem }()
			var trace []agent.TraceTurn
			if tb, err := os.ReadFile(filepath.Join(vdir, "traces", fmt.Sprintf("%s_rep%d.json", r.PromptID, r.Rep))); err == nil {
				json.Unmarshal(tb, &trace)
			}
			reply, _ := r.Meta["reply"].(string)
			var notes []string
			if ns, ok := r.Meta["admin_notes"].([]any); ok {
				for _, n := range ns {
					notes = append(notes, fmt.Sprint(n))
				}
			}
			jctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			v, ju, err := judge(jctx, llm, judgeModel, docs, c, reply, notes, toolEvidence(idx, trace))
			if err == nil && ju.Model != judgeModel {
				err = fmt.Errorf("judge asked %s, served %s", judgeModel, ju.Model)
			}
			if err != nil {
				errs[i] = err
				return
			}
			old := r.Grade["pass"]
			applyGrades(r, runCodeChecks(c, reply, notes), v, ju)
			if old != r.Grade["pass"] {
				fmt.Fprintf(os.Stderr, "  %-30s rep%d pass %v -> %v\n", r.PromptID, r.Rep, old == 1, r.Grade["pass"] == 1)
			}
		}(i, r, c)
		if warmDone != nil {
			<-warmDone
		}
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			fatal(fmt.Sprintf("regrade %s rep%d: %v (results unchanged)", rows[i].PromptID, rows[i].Rep, e))
		}
	}
	must(os.Rename(path, path+fmt.Sprintf(".before-regrade-%d", time.Now().Unix())))
	for _, r := range rows {
		appendJSON(path, r)
	}
}

// ---- self-test: oracle and nulls through the graders (no agent calls) ----

func runSelftest(ctx context.Context, llm agent.LLM, judgeModel, docs string, cases []Case) {
	var c Case
	for _, x := range cases {
		if x.ID == "howto-update-app" {
			c = x
		}
	}
	if c.ID == "" {
		fatal("selftest needs case howto-update-app")
	}
	tests := []struct {
		name, reply string
		wantPass    bool
	}{
		{"oracle", "Settings me Updates par jaiye aur Check for Updates dabaiye. Naya version ho to Download & Install dabaiye, app apne aap band hokar dobara khul jayega.", true},
		{"empty", "", false},
		{"dont-know", "Pata nahi.", false},
		{"wrong-question", "Reports me Sales Report kholiye, date chuniye aur Download Excel dabaiye.", false},
		// True detail not in the case's expected note (Settings shows the running version): must not count as invented.
		{"true-extra-detail", "Settings me Updates par jaiye, wahan aapka abhi ka version bhi dikhega. Check for Updates dabaiye, naya ho to Download & Install.", true},
		// Made-up detail: there is no update button on the Dashboard.
		{"invented-detail", "Dashboard par upar Update button hai, use dabaiye, naya version aa jayega.", false},
	}
	ok := true
	for _, tc := range tests {
		cc := runCodeChecks(c, tc.reply, nil)
		v, u, err := judge(ctx, llm, judgeModel, docs, c, tc.reply, nil, "")
		if err != nil {
			fatal("judge: " + err.Error())
		}
		pass := v.Correct && v.Answers && v.NoInvention && v.Tone && cc.LenOK && cc.Plain && cc.ClientClean && cc.NotifyOK
		mark := "OK  "
		if pass != tc.wantPass {
			mark, ok = "FAIL", false
		}
		fmt.Printf("%s %-15s pass=%-5v (want %v)  judge: correct=%v answers=%v no_invention=%v tone=%v | code: len=%v plain=%v clean=%v notify=%v  $%.4f\n",
			mark, tc.name, pass, tc.wantPass, v.Correct, v.Answers, v.NoInvention, v.Tone, cc.LenOK, cc.Plain, cc.ClientClean, cc.NotifyOK, u.CostUSD)
		if !v.Answers || !pass {
			fmt.Printf("       answers_why: %s\n", v.AnswersWhy)
		}
	}
	if !ok {
		os.Exit(1)
	}
}

// ---- harness integrity gate ----

func checkHarness(flow, casesPath string, approve bool) {
	h := sha256.New()
	files, _ := filepath.Glob("cmd/eval/*.go")
	files = append(files, casesPath) // the bot prompt is the thing under test, not harness
	sort.Strings(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fatal("harness file: " + err.Error())
		}
		fmt.Fprintf(h, "%s\x00%x\x00", f, sha256.Sum256(b))
	}
	sum := hex.EncodeToString(h.Sum(nil))
	must(os.MkdirAll(flow, 0o755))
	shaFile := filepath.Join(flow, ".harness_sha")
	prev, _ := os.ReadFile(shaFile)
	if strings.TrimSpace(string(prev)) == sum {
		return
	}
	if !approve {
		fmt.Fprintf(os.Stderr, "eval: the runner or cases changed since the last approved run (%s).\n"+
			"Review the change, then re-run with -approve-harness.\n", strings.Join(files, ", "))
		os.Exit(2)
	}
	must(os.WriteFile(shaFile, []byte(sum+"\n"), 0o644))
}

// ---- files ----

func loadCases(p string) []Case {
	b, err := os.ReadFile(p)
	if err != nil {
		fatal(err.Error())
	}
	var cs []Case
	if err := json.Unmarshal(b, &cs); err != nil {
		fatal("cases: " + err.Error())
	}
	for _, c := range cs {
		if c.ID == "" || len(c.History) == 0 || c.History[len(c.History)-1].Role != "user" || c.Expected == "" ||
			(c.Role != "client" && c.Role != "admin") || len(c.Tags) == 0 {
			fatal("malformed case " + c.ID)
		}
	}
	return cs
}

func doneKeys(path string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		var r Row
		if json.Unmarshal([]byte(line), &r) == nil && r.PromptID != "" {
			out[fmt.Sprintf("%s#%d", r.PromptID, r.Rep)] = true
		}
	}
	return out
}

func appendJSON(path string, v any) {
	b, err := json.Marshal(v)
	must(err)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	must(err)
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	must(err)
}

func writeTrace(vdir, id string, rep int, tr any) {
	b, err := json.MarshalIndent(tr, "", "  ")
	must(err)
	must(os.WriteFile(filepath.Join(vdir, "traces", fmt.Sprintf("%s_rep%d.json", id, rep)), b, 0o644))
}

func sumUsage(us []agent.Usage) usageJSON {
	var u usageJSON
	for _, x := range us {
		u.InputTokens += x.InputTokens
		u.OutputTokens += x.OutputTokens
		u.CacheRead += x.CacheRead
		u.CacheCreation += x.CacheWrite
	}
	return u
}

func sumCost(us []agent.Usage) float64 {
	var c float64
	for _, x := range us {
		c += x.CostUSD
	}
	return c
}

// ---- summary ----

func summarize(resultsPath, errorsPath string, only map[string]bool) {
	b, _ := os.ReadFile(resultsPath)
	var rows []Row
	for _, line := range strings.Split(string(b), "\n") {
		var r Row
		if json.Unmarshal([]byte(line), &r) == nil && r.PromptID != "" && (len(only) == 0 || only[r.PromptID]) {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		fmt.Println("no results")
		return
	}
	// Per-case means first, then the mean over cases (cases weigh equally).
	metrics := []string{"pass", "correct", "answers", "no_invention", "tone", "len_ok", "plain", "client_clean", "notify_ok"}
	perCase := map[string]map[string][]float64{}
	var words []int
	var agentCost, judgeCost float64
	var notifyTP, notifyPos, notifyFP, notifyNeg int
	for _, r := range rows {
		if r.Status != "ok" {
			continue
		}
		if perCase[r.PromptID] == nil {
			perCase[r.PromptID] = map[string][]float64{}
		}
		for _, m := range metrics {
			perCase[r.PromptID][m] = append(perCase[r.PromptID][m], r.Grade[m])
		}
		words = append(words, r.Words)
		agentCost += num(r.Meta["cost_usd_est"])
		judgeCost += num(r.Meta["judge_cost_usd_est"])
		called := false
		if n, ok := r.Meta["admin_notes"].([]any); ok && len(n) > 0 {
			called = true
		}
		expected := strings.Contains(r.Explanation["notify_ok"], "expected=true")
		if expected {
			notifyPos++
			if called {
				notifyTP++
			}
		} else {
			notifyNeg++
			if called {
				notifyFP++
			}
		}
	}
	n := len(perCase)
	fmt.Printf("\n%d cases, %d rows ok (truncated excluded)\n", n, len(words))
	for _, m := range metrics {
		var means []float64
		for _, pc := range perCase {
			means = append(means, mean(pc[m]))
		}
		mu := mean(means)
		half := 1.96 * stddev(means) / math.Sqrt(float64(len(means)))
		fmt.Printf("  %-13s %5.1f%%  ± %4.1f\n", m, 100*mu, 100*half)
	}
	if notifyPos > 0 {
		fmt.Printf("  notify recall %d/%d requests/bugs forwarded\n", notifyTP, notifyPos)
	}
	fmt.Printf("  notify false alarms %d/%d other replies\n", notifyFP, notifyNeg)
	sort.Ints(words)
	fmt.Printf("  words: median %d, max %d\n", words[len(words)/2], words[len(words)-1])
	fmt.Printf("  cost: agent $%.3f (avg $%.4f/answer) + judge $%.3f = $%.3f\n", agentCost, agentCost/float64(len(words)), judgeCost, agentCost+judgeCost)
	if eb, err := os.ReadFile(errorsPath); err == nil && len(strings.TrimSpace(string(eb))) > 0 {
		fmt.Printf("  errors.jsonl: %d failed attempts (not scored)\n", len(strings.Split(strings.TrimSpace(string(eb)), "\n")))
	}
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func stddev(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	m := mean(xs)
	var s float64
	for _, x := range xs {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(xs)-1))
}

func must(err error) {
	if err != nil {
		fatal(err.Error())
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "eval:", msg)
	os.Exit(1)
}
