package telegram

import "encoding/json"

// Only the fields the bot reads. Unknown fields are ignored by encoding/json, and the
// raw update is kept in the inbox, so later milestones can read more without loss.

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// CallbackQuery is a tap on an inline button. Data is the button's callback_data.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    *User    `json:"from"`
	Message *Message `json:"message"` // the message the buttons are on (may be absent if very old)
	Data    string   `json:"data"`
}

// Button is one inline keyboard button. Data must be ≤ 64 bytes.
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private | group | supergroup | channel
}

type Message struct {
	MessageID    int64            `json:"message_id"`
	From         *User            `json:"from"`
	Chat         Chat             `json:"chat"`
	Text         string           `json:"text"`
	Caption      string           `json:"caption"`
	Voice        *Voice           `json:"voice"`
	Audio        *json.RawMessage `json:"audio"`
	Photo        []PhotoSize      `json:"photo"`
	Document     *Document        `json:"document"`
	MediaGroupID string           `json:"media_group_id"` // set on each item of an album
	// ReplyTo is the message this one replies to (Harshit answers a plan question by
	// replying to it). Telegram doesn't nest it further.
	ReplyTo *Message `json:"reply_to_message"`
}

// PhotoSize is one size of a photo; Telegram sends several, smallest first.
type PhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size"`
}

// Document is a file sent as a file (not compressed as a photo).
type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

// BestPhoto is the largest size Telegram lets the bot download.
func (m *Message) BestPhoto() (PhotoSize, bool) {
	for i := len(m.Photo) - 1; i >= 0; i-- {
		if p := m.Photo[i]; p.FileSize <= MaxDownload {
			return p, true
		}
	}
	return PhotoSize{}, false
}

// Voice is a Telegram voice note (OGG/Opus).
type Voice struct {
	FileID   string `json:"file_id"`
	Duration int    `json:"duration"` // seconds
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

// Kind classifies a message for the messages table.
func (m *Message) Kind() string {
	switch {
	case m.Voice != nil: // music/audio files are not voice notes
		return "voice"
	case len(m.Photo) > 0:
		return "photo"
	case m.Document != nil:
		return "document"
	case m.Text != "":
		return "text"
	default:
		return "other"
	}
}

// UpdateID extracts update_id from a raw update without decoding the rest.
func UpdateID(raw json.RawMessage) (int64, error) {
	var u struct {
		UpdateID int64 `json:"update_id"`
	}
	err := json.Unmarshal(raw, &u)
	return u.UpdateID, err
}
