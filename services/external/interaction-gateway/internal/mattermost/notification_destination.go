package mattermost

import (
	"context"
	"net/http"

	"github.com/mattermost/mattermost/server/public/model"
)

// readNotificationBot requires the authenticated account to be an active bot and checks the
// immutable identity when one has already been recorded by the owner.
// readNotificationBot требует действующую учётную запись бота и проверяет её точный ID,
// если владелец уже закрепил его в подписке.
func readNotificationBot(ctx context.Context, client *model.Client4, expectedID string) (string, error) {
	if expectedID != "" && !model.IsValidId(expectedID) {
		return "", errConfiguration
	}
	bot, response, err := client.GetMe(ctx, "")
	if err != nil {
		return "", classify(err)
	}
	if response == nil || response.StatusCode != http.StatusOK || bot == nil || !bot.IsBot ||
		bot.DeleteAt != 0 || !model.IsValidId(bot.Id) || (expectedID != "" && bot.Id != expectedID) {
		return "", errResponse
	}
	return bot.Id, nil
}

// readNotificationRecipient verifies the exact active human account named by the owner pin.
// No usernames, search results or caller-specified display names enter the destination.
// readNotificationRecipient сверяет точный действующий аккаунт человека из привязки владельца.
// Имена, результаты поиска и пользовательские подписи не определяют получателя.
func readNotificationRecipient(ctx context.Context, client *model.Client4, userID string) error {
	if !model.IsValidId(userID) {
		return errConfiguration
	}
	user, response, err := client.GetUser(ctx, userID, "")
	if err != nil {
		return classify(err)
	}
	if response == nil || response.StatusCode != http.StatusOK || user == nil || user.Id != userID || user.IsBot || user.DeleteAt != 0 {
		return errResponse
	}
	return nil
}

// resolveNotificationDirectChannel is used after owner consent for the exact bot and recipient.
// Before allowing a post it reads back both members of the returned private conversation.
// resolveNotificationDirectChannel вызывается после согласия, закрепившего бота и получателя.
// Перед отправкой сообщения функция сверяет обоих участников возвращённого личного канала.
func resolveNotificationDirectChannel(ctx context.Context, client *model.Client4, botID, userID string) (*model.Channel, error) {
	if !model.IsValidId(botID) || !model.IsValidId(userID) || botID == userID {
		return nil, errConfiguration
	}
	channel, response, err := client.CreateDirectChannel(ctx, botID, userID)
	if err != nil {
		return nil, classify(err)
	}
	if response == nil || response.StatusCode != http.StatusCreated || channel == nil {
		return nil, errResponse
	}
	if err := verifyNotificationDirectChannel(ctx, client, channel, channel.Id, botID, userID); err != nil {
		return nil, err
	}
	return channel, nil
}

// verifyNotificationDirectChannel rejects other channel kinds and reads back the two exact participants.
// verifyNotificationDirectChannel отклоняет другие виды каналов и сверяет двух точных участников.
func verifyNotificationDirectChannel(ctx context.Context, client *model.Client4, channel *model.Channel, expectedID, botID, userID string) error {
	if channel == nil || !model.IsValidId(channel.Id) || channel.Id != expectedID ||
		channel.Type != model.ChannelTypeDirect || channel.DeleteAt != 0 || channel.TeamId != "" {
		return errResponse
	}
	members, response, err := client.GetChannelMembers(ctx, channel.Id, 0, 3, "")
	if err != nil {
		return classify(err)
	}
	if response == nil || response.StatusCode != http.StatusOK || len(members) != 2 ||
		members[0].ChannelId != channel.Id || members[1].ChannelId != channel.Id {
		return errResponse
	}
	first, second := members[0].UserId, members[1].UserId
	if (first != botID || second != userID) && (first != userID || second != botID) {
		return errResponse
	}
	return nil
}
