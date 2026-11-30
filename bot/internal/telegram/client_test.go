package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const tok = "123456:SECRET-token"

func TestSendMessageAndGetUpdates(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			io.WriteString(w, `{"ok":true,"result":{"message_id":42}}`)
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			io.WriteString(w, `{"ok":true,"result":[{"update_id":7,"message":{"message_id":1,"chat":{"id":5,"type":"private"},"text":"hi"}}]}`)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, tok)

	id, err := c.SendMessage(context.Background(), 5, "namaste")
	if err != nil || id != 42 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if gotPath != "/bot"+tok+"/sendMessage" || !strings.Contains(gotBody, `"text":"namaste"`) {
		t.Fatalf("path=%s body=%s", gotPath, gotBody)
	}

	ups, err := c.GetUpdates(context.Background(), 7, time.Second)
	if err != nil || len(ups) != 1 {
		t.Fatalf("updates=%v err=%v", ups, err)
	}
	if !strings.Contains(gotBody, `"offset":7`) {
		t.Fatalf("offset not sent: %s", gotBody)
	}
	var u Update
	json.Unmarshal(ups[0], &u)
	if u.UpdateID != 7 || u.Message.Text != "hi" || u.Message.Kind() != "text" {
		t.Fatalf("decoded %+v", u)
	}
}

func TestAPIErrorsAndRetryable(t *testing.T) {
	cases := []struct {
		body      string
		status    int
		retryable bool
		after     time.Duration
	}{
		{`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`, 429, true, 3 * time.Second},
		{`{"ok":false,"error_code":502,"description":"Bad Gateway"}`, 502, true, 0},
		{`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, 403, false, 0},
		{`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, 400, false, 0},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		_, err := NewClient(srv.URL, tok).SendMessage(context.Background(), 1, "x")
		srv.Close()
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != tc.status || ae.RetryAfter != tc.after {
			t.Errorf("%d: err=%v", tc.status, err)
		}
		if Retryable(err) != tc.retryable {
			t.Errorf("%d: Retryable=%v want %v", tc.status, Retryable(err), tc.retryable)
		}
	}
}

func TestNetworkErrorNeverLeaksToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // connection refused
	_, err := NewClient(url, tok).SendMessage(context.Background(), 1, "x")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("token leaked: %v", err)
	}
	if !Retryable(err) {
		t.Fatal("network errors should be retryable")
	}
}

func TestSplitText(t *testing.T) {
	if got := SplitText("short", 10); len(got) != 1 || got[0] != "short" {
		t.Fatalf("%q", got)
	}
	got := SplitText("para one\n\npara two is longer", 15)
	if len(got) != 3 || got[0] != "para one" || got[1] != "para two is" || got[2] != "longer" {
		t.Fatalf("%q", got)
	}
	hindi := strings.Repeat("नमस्ते ", 10) // multi-byte runes must not be cut mid-rune
	for _, c := range SplitText(hindi, 13) {
		if len([]rune(c)) > 13 || strings.ContainsRune(c, '�') {
			t.Fatalf("bad chunk %q", c)
		}
	}
	if got := SplitText(strings.Repeat("x", 25), 10); len(got) != 3 {
		t.Fatalf("no-space text: %q", got)
	}
}

func TestKind(t *testing.T) {
	raw := json.RawMessage(`{}`)
	if k := (&Message{Voice: &Voice{FileID: "f"}}).Kind(); k != "voice" {
		t.Fatal(k)
	}
	if k := (&Message{Photo: &raw, Caption: "c"}).Kind(); k != "photo" {
		t.Fatal(k)
	}
	if k := (&Message{}).Kind(); k != "other" {
		t.Fatal(k)
	}
}

func TestDownloadFileAndSendVoice(t *testing.T) {
	var voiceCT, voiceChat, voiceDur string
	var voiceBytes []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			io.WriteString(w, `{"ok":true,"result":{"file_id":"F","file_path":"voice/file_7.oga","file_size":3}}`)
		case r.URL.Path == "/file/bot"+tok+"/voice/file_7.oga":
			io.WriteString(w, "OGG")
		case strings.HasSuffix(r.URL.Path, "/sendVoice"):
			r.ParseMultipartForm(1 << 20)
			voiceChat, voiceDur = r.FormValue("chat_id"), r.FormValue("duration")
			f, h, _ := r.FormFile("voice")
			voiceCT = h.Header.Get("Content-Type")
			voiceBytes, _ = io.ReadAll(f)
			io.WriteString(w, `{"ok":true,"result":{"message_id":9}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, tok)
	b, err := c.DownloadFile(context.Background(), "F")
	if err != nil || string(b) != "OGG" {
		t.Fatalf("download = %q, %v", b, err)
	}
	id, err := c.SendVoice(context.Background(), 42, []byte("OggS..."), 7)
	if err != nil || id != 9 || voiceChat != "42" || voiceDur != "7" || voiceCT != "audio/ogg" || string(voiceBytes) != "OggS..." {
		t.Fatalf("id=%d err=%v chat=%s dur=%s ct=%s bytes=%q", id, err, voiceChat, voiceDur, voiceCT, voiceBytes)
	}
}

func TestDownloadErrorNeverLeaksToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getFile") {
			io.WriteString(w, `{"ok":true,"result":{"file_path":"x.oga","file_size":1}}`)
			return
		}
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close() // drop the connection mid-download
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, tok).DownloadFile(context.Background(), "F")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err = %v", err)
	}
}
