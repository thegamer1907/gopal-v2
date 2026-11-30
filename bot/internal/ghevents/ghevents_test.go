package ghevents

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestListenerRelaysRelevantEventsOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("accept %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ready\ndata: {}\n\n")
		fmt.Fprint(w, "event: ping\ndata: {}\n\n")
		fmt.Fprint(w, `data: {"x-github-event":"workflow_run","x-github-delivery":"d1","body":{"action":"completed"}}`+"\n\n")
		fmt.Fprint(w, `data: {"x-github-event":"workflow_run","x-github-delivery":"d1","body":{}}`+"\n\n") // duplicate
		fmt.Fprint(w, `data: {"x-github-event":"star","x-github-delivery":"d2","body":{}}`+"\n\n")           // irrelevant
		fmt.Fprint(w, `data: {"x-github-event":"pull_request",`+"\n"+`data: "x-github-delivery":"d3"}`+"\n\n")  // multi-line data
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()

	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{URL: srv.URL, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), OnEvent: func(e, d string) {
		mu.Lock()
		got = append(got, e+"/"+d)
		mu.Unlock()
	}}
	go l.Run(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	mu.Lock()
	defer mu.Unlock()
	// The relay closes the stream, the listener reconnects and sees d1/d3 again: deduped.
	if len(got) != 2 || got[0] != "workflow_run/d1" || got[1] != "pull_request/d3" {
		t.Fatalf("got %v", got)
	}
}
