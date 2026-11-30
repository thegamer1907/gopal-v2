// Package ghevents receives GitHub webhook events relayed by a smee.io channel
// (https://smee.io), so the bot can run on a laptop with no public address.
//
// Events are only nudges: the bot never trusts their contents and re-reads the truth
// from GitHub with its App token (runner.Reconcile). That's also why the relay is fine:
// smee re-serializes the JSON, so GitHub's signature can't be checked on this path, and
// a forged event can cause at most an extra look at GitHub. A missed event is caught by
// the reconciler's regular check. (On a server, GitHub can post to the bot directly.)
package ghevents

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Relevant are the events that can move a request along.
var Relevant = map[string]bool{
	"pull_request": true, "pull_request_review": true, "workflow_run": true, "check_suite": true,
	"release": true, "issue_comment": true, "issues": true, "push": true, "create": true,
}

type Listener struct {
	URL     string // https://smee.io/<channel>
	HTTP    *http.Client
	Log     *slog.Logger
	OnEvent func(event, delivery string) // called for each new relevant event

	seen  map[string]bool
	order []string
}

// Run listens until ctx ends, reconnecting with backoff.
func (l *Listener) Run(ctx context.Context) {
	if l.HTTP == nil {
		l.HTTP = &http.Client{} // no timeout: it's a long-lived stream
	}
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	wait := 2 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := l.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			wait = 2 * time.Second // it was working: reconnect quickly
		}
		l.Log.Warn("webhook relay disconnected; reconnecting", "err", err, "in", wait.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

func (l *Listener) stream(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := l.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("relay answered %s", resp.Status)
	}
	l.Log.Info("listening for GitHub events", "relay", "smee.io")
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20) // webhook bodies can be large
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		case line == "":
			if data.Len() > 0 {
				l.handle(data.String())
				data.Reset()
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return fmt.Errorf("relay closed the stream")
}

// handle reads one relayed message: GitHub's headers come as top-level fields.
func (l *Listener) handle(msg string) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(msg), &m) != nil {
		return
	}
	var event, delivery string
	json.Unmarshal(m["x-github-event"], &event)
	json.Unmarshal(m["x-github-delivery"], &delivery)
	if event == "" || !Relevant[event] {
		return
	}
	if delivery != "" {
		if l.seen[delivery] {
			return
		}
		l.seen[delivery] = true
		l.order = append(l.order, delivery)
		if len(l.order) > 500 {
			delete(l.seen, l.order[0])
			l.order = l.order[1:]
		}
	}
	l.Log.Debug("github event", "event", event, "delivery", delivery)
	if l.OnEvent != nil {
		l.OnEvent(event, delivery)
	}
}
