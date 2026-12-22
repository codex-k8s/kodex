package opencode

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// SettledReply identifies a visible answer completed before another confirmed input in this execution.
// SettledReply обозначает ответ, завершённый перед подтверждённой досылкой в этом выполнении.
type SettledReply struct {
	ID   string
	Text string
}

// EarlierReplies reads a bounded suffix only after successful settlement. Missing evidence never restarts execution.
// EarlierReplies читает ограниченный конец истории после успеха. Пробелы в истории не запускают повторное исполнение.
func (client *Client) EarlierReplies(ctx context.Context, sessionID, inputID, final string, delivered map[string]bool) []SettledReply {
	if !nativeSessionPattern.MatchString(sessionID) || !ValidInputIdentity(inputID) || len(delivered) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	path := "/api/session/" + sessionID + "/message?limit=16&"
	query := "order=desc"
	var messages []v2Message
	for range 16 {
		var page struct {
			Data   []v2Message
			Cursor struct{ Next string }
		}
		if err := client.call(ctx, http.MethodGet, path+query, nil, &page); err != nil || len(page.Data) == 0 || len(page.Data) > 16 {
			return nil
		}
		for _, item := range page.Data {
			if len(messages) > 0 && item.Type == "idle" || item.Type == "compaction" {
				return nil
			}
			messages = append(messages, item)
			if item.ID == inputID {
				return settledReplies(messages, final, delivered)
			}
		}
		if page.Cursor.Next == "" || len(page.Cursor.Next) > 2048 {
			return nil
		}
		query = "cursor=" + url.QueryEscape(page.Cursor.Next)
	}
	return nil
}

// settledReplies checks the newest-first interval between the current idle record and the exact opening input.
// settledReplies сверяет историю в обратном порядке от текущего завершения до точного начального сообщения.
func settledReplies(messages []v2Message, final string, delivered map[string]bool) []SettledReply {
	last := len(messages) - 1
	if last < 4 || messages[last].Type != "user" || messages[0].Type != "idle" || messages[0].Outcome != "succeeded" || messages[0].Error != nil {
		return nil
	}
	seen := make(map[string]bool)
	var replies []SettledReply
	for i := last; i >= 1; i-- {
		item := messages[i]
		if !ValidInputIdentity(item.ID) || seen[item.ID] || item.Error != nil || item.Time.Created <= 0 {
			return nil
		}
		seen[item.ID] = true
		switch item.Type {
		case "user":
			if i != last && !delivered[item.ID] || i == 1 {
				return nil
			}
		case "assistant":
			if item.Finish == "tool-calls" && i != 1 {
				continue
			}
			if item.Finish != "stop" || item.Time.Completed < item.Time.Created || item.Time.Completed > messages[0].Time.Created || item.Time.Created < messages[last].Time.Created {
				return nil
			}
			text, err := replyText(item)
			if err != nil {
				return nil
			}
			if i == 1 {
				if text != final {
					return nil
				}
				return replies
			}
			if messages[i-1].Type != "user" {
				return nil
			}
			replies = append(replies, SettledReply{ID: item.ID, Text: text})
		default:
			return nil
		}
	}
	return nil
}
