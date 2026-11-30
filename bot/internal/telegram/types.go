package telegram

import "encoding/json"

// Only the fields the bot reads. Unknown fields are ignored by encoding/json, and the
// raw update is kept in the inbox, so later milestones can read more without loss.

type Update struct {
	UpdateID int64    `json:"update_id"`
	Message  *Message `json:"message"`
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
	MessageID int64            `json:"message_id"`
	From      *User            `json:"from"`
	Chat      Chat             `json:"chat"`
	Text      string           `json:"text"`
	Caption   string           `json:"caption"`
	Voice     *Voice           `json:"voice"`
	Audio     *json.RawMessage `json:"audio"`
	Photo     *json.RawMessage `json:"photo"`
	Document  *json.RawMessage `json:"document"`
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
	case m.Photo != nil:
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
