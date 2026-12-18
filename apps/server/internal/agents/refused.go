package agents

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxRefusal caps the reason kept from a refusal, so a provider cannot fill the owner's screens.
const MaxRefusal = 200

// Refused is an answer outside 2xx, with the reason the provider gave when it sent one we can read.
type Refused struct {
	Status  int
	Message string
}

func (r *Refused) Error() string {
	if r.Message == "" {
		return "agent answered " + strconv.Itoa(r.Status)
	}
	return "agent answered " + strconv.Itoa(r.Status) + ": " + r.Message
}

// refusal reads the reason from the error shapes OpenAI-compatible APIs and the claude runner use. The key is
// removed in case a provider echoes it; a string too short to be a real key would only garble the reason.
func refusal(status int, body []byte, key string) *Refused {
	var shaped struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	var msg string
	if json.Unmarshal(body, &shaped) == nil {
		var nested struct {
			Message string `json:"message"`
		}
		switch {
		case json.Unmarshal(shaped.Error, &msg) == nil:
		case json.Unmarshal(shaped.Error, &nested) == nil:
			msg = nested.Message
		default:
			msg = shaped.Message
		}
	}
	if len(key) >= 8 {
		msg = strings.ReplaceAll(msg, key, "…")
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if utf8.RuneCountInString(msg) > MaxRefusal {
		msg = string([]rune(msg)[:MaxRefusal-1]) + "…"
	}
	return &Refused{Status: status, Message: msg}
}
