package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	if k := (&Message{Voice: &Voice{FileID: "f"}}).Kind(); k != "voice" {
		t.Fatal(k)
	}
	m := &Message{Photo: []PhotoSize{{FileID: "s", FileSize: 10}, {FileID: "m", FileSize: 100}, {FileID: "huge", FileSize: MaxDownload + 1}}, Caption: "c"}
	if k := m.Kind(); k != "photo" {
		t.Fatal(k)
	}
	if p, ok := m.BestPhoto(); !ok || p.FileID != "m" {
		t.Fatalf("best photo %+v", p)
	}
	if k := (&Message{Document: &Document{FileName: "a.pdf"}}).Kind(); k != "document" {
		t.Fatal(k)
	}
	if k := (&Message{}).Kind(); k != "other" {
		t.Fatal(k)
	}
}

func TestCopyMessage(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/copyMessage") {
			t.Errorf("path %s", r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"ok":true,"result":{"message_id":77}}`))
	}))
	defer srv.Close()
	id, err := NewClient(srv.URL, "TOKEN").CopyMessage(context.Background(), 1, 2, 3)
	if err != nil || id != 77 {
		t.Fatalf("id %d err %v", id, err)
	}
	if got["chat_id"] != 1.0 || got["from_chat_id"] != 2.0 || got["message_id"] != 3.0 {
		t.Fatalf("params %v", got)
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

func TestButtonsCallbacksAndClear(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		calls, bodies = append(calls, method), append(bodies, body)
		switch method {
		case "sendMessage":
			w.Write([]byte(`{"ok":true,"result":{"message_id":5}}`))
		case "editMessageReplyMarkup":
			w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
		default:
			w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()
	c, ctx := NewClient(srv.URL, "TOKEN"), context.Background()
	id, err := c.SendButtons(ctx, 1, "pick", [][]Button{{{Text: "✅", Data: "t:abc"}}})
	if err != nil || id != 5 {
		t.Fatalf("%d %v", id, err)
	}
	kb := bodies[0]["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)[0].(map[string]any)
	if kb["text"] != "✅" || kb["callback_data"] != "t:abc" {
		t.Fatalf("keyboard %v", kb)
	}
	if err := c.AnswerCallback(ctx, "cb1", "old"); err != nil || bodies[1]["callback_query_id"] != "cb1" || bodies[1]["text"] != "old" {
		t.Fatalf("answer %v %v", bodies[1], err)
	}
	if err := c.ClearButtons(ctx, 1, 5); err != nil {
		t.Fatalf("'not modified' must count as cleared: %v", err)
	}
	var u Update
	json.Unmarshal([]byte(`{"update_id":9,"callback_query":{"id":"q","from":{"id":3},"message":{"message_id":5,"chat":{"id":1,"type":"private"}},"data":"t:abc"}}`), &u)
	if u.CallbackQuery == nil || u.CallbackQuery.Data != "t:abc" || u.CallbackQuery.Message.MessageID != 5 {
		t.Fatalf("callback decode %+v", u.CallbackQuery)
	}
}

func TestSendPhotos(t *testing.T) {
	var method, media string
	var files []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		media = r.FormValue("media")
		files = nil
		for name := range r.MultipartForm.File {
			files = append(files, name)
		}
		if method == "sendMediaGroup" {
			w.Write([]byte(`{"ok":true,"result":[{"message_id":7},{"message_id":8}]}`))
		} else {
			w.Write([]byte(`{"ok":true,"result":{"message_id":9}}`))
		}
	}))
	defer srv.Close()
	c, ctx := NewClient(srv.URL, "T"), context.Background()
	id, err := c.SendPhotos(ctx, 1, []Photo{{PNG: []byte("a"), Caption: "Pehle"}, {PNG: []byte("b"), Caption: "Ab"}})
	if err != nil || id != 7 || method != "sendMediaGroup" || len(files) != 2 ||
		media != `[{"caption":"Pehle","media":"attach://p0","type":"photo"},{"caption":"Ab","media":"attach://p1","type":"photo"}]` {
		t.Fatalf("group: id=%d err=%v method=%s files=%v media=%s", id, err, method, files, media)
	}
	if id, err := c.SendPhotos(ctx, 1, []Photo{{PNG: []byte("a")}}); err != nil || id != 9 || method != "sendPhoto" {
		t.Fatalf("single: %d %v %s", id, err, method)
	}
	if _, err := c.SendPhotos(ctx, 1, make([]Photo, 11)); err == nil {
		t.Fatal("11 photos accepted")
	}
}

func TestSetWebhook(t *testing.T) {
	var gotPath string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer srv.Close()
	if err := NewClient(srv.URL, tok).SetWebhook(context.Background(), "https://1-2-3-4.sslip.io/tg/x", "sec_ret"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/bot"+tok+"/setWebhook" || got["url"] != "https://1-2-3-4.sslip.io/tg/x" || got["secret_token"] != "sec_ret" ||
		got["drop_pending_updates"] != false || fmt.Sprint(got["allowed_updates"]) != "[message callback_query]" {
		t.Fatalf("path %s body %v", gotPath, got)
	}
}
