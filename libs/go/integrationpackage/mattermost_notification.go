package integrationpackage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// MattermostNotificationKey identifies the closed interaction-delivery path. It is not a callable capability in a Mattermost package.
// MattermostNotificationKey обозначает закрытый путь доставки. Этот ключ не является вызываемой возможностью пакета Mattermost.
const MattermostNotificationKey = "mattermost.subscription_notifications"

// MattermostUserOrChannelID restricts provider selectors to immutable Mattermost IDs.
// MattermostUserOrChannelID допускает для выбора назначения только неизменяемые ID Mattermost.
var MattermostUserOrChannelID = regexp.MustCompile(`^[a-z0-9]{26}$`)

// MattermostNotificationSnapshot carries only owner-derived subscription coordinates and a fixed event.
// MattermostNotificationSnapshot содержит только координаты подписки от владельца и фиксированное событие.
type MattermostNotificationSnapshot struct {
	SubscriptionRef     string    `json:"subscriptionRef"`
	SubscriptionVersion int64     `json:"subscriptionVersion"`
	ScopeDigest         string    `json:"scopeDigest"`
	EventType           string    `json:"eventType"`
	ProjectRef          string    `json:"projectRef"`
	RunRef              string    `json:"runRef,omitempty"`
	GateRef             string    `json:"gateRef,omitempty"`
	PublicOrigin        string    `json:"publicOrigin"`
	BotUserID           string    `json:"botUserId,omitempty"`
	RecipientUserID     string    `json:"recipientUserId,omitempty"`
	TeamID              string    `json:"teamId,omitempty"`
	ChannelID           string    `json:"channelId,omitempty"`
	BindingTeamID       string    `json:"bindingTeamId,omitempty"`
	BindingChannelID    string    `json:"bindingChannelId,omitempty"`
	ExpiresAt           time.Time `json:"expiresAt"`
}

// MattermostNotificationDigest binds one exact destination revision, fixed source and public link origin.
// MattermostNotificationDigest закрепляет точную редакцию назначения, фиксированный источник и адрес безопасной ссылки.
func MattermostNotificationDigest(input MattermostNotificationSnapshot) (string, error) {
	eventValid := input.EventType == "FINISHED" || input.EventType == "FAILED" ||
		input.EventType == "HUMAN_GATE" || input.EventType == "TEST"
	routeValid := boundedMattermostNotificationRef(input.ProjectRef) &&
		((input.EventType == "TEST" && input.RunRef == "") ||
			(input.EventType != "TEST" && boundedMattermostNotificationRef(input.RunRef))) &&
		((input.EventType == "HUMAN_GATE" && boundedMattermostNotificationRef(input.GateRef)) ||
			(input.EventType != "HUMAN_GATE" && input.GateRef == ""))
	unverified := input.BotUserID == "" && input.TeamID == "" && input.ChannelID == ""
	destinationValid := (unverified && input.EventType == "TEST") ||
		(MattermostUserOrChannelID.MatchString(input.BotUserID) && MattermostUserOrChannelID.MatchString(input.TeamID) &&
			MattermostUserOrChannelID.MatchString(input.ChannelID))
	bindingValid := (input.RecipientUserID == "" && input.BindingTeamID == "" && input.BindingChannelID == "") ||
		(input.RecipientUserID != "" && MattermostUserOrChannelID.MatchString(input.BindingTeamID) &&
			MattermostUserOrChannelID.MatchString(input.BindingChannelID))
	if !eventValid || !routeValid || !destinationValid || !bindingValid || !boundedMattermostNotificationRef(input.SubscriptionRef) ||
		input.SubscriptionVersion < 1 || input.ExpiresAt.IsZero() || len(input.ScopeDigest) != 64 ||
		ValidateTelegramPublicOrigin(input.PublicOrigin) != nil ||
		(input.RecipientUserID != "" && (!MattermostUserOrChannelID.MatchString(input.RecipientUserID) || input.RecipientUserID == input.BotUserID)) {
		return "", errors.New("invalid Mattermost notification snapshot")
	}
	if _, err := hex.DecodeString(input.ScopeDigest); err != nil {
		return "", errors.New("invalid Mattermost notification scope digest")
	}
	input.ExpiresAt = input.ExpiresAt.UTC()
	raw, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

// boundedMattermostNotificationRef excludes delimiters from owner-issued URL path components.
// boundedMattermostNotificationRef исключает разделители из выданных владельцем компонентов пути.
func boundedMattermostNotificationRef(ref string) bool {
	if len(ref) < 8 || len(ref) > 96 {
		return false
	}
	for i := range len(ref) {
		b := ref[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}
