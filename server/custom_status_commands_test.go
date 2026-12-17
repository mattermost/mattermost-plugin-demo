package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func newCustomStatusTestPlugin(api *plugintest.API) *Plugin {
	p := &Plugin{}
	p.API = api
	return p
}

func executeCustomStatusCommand(t *testing.T, p *Plugin, userID, command string) *model.CommandResponse {
	t.Helper()

	response, appErr := p.ExecuteCommand(nil, &model.CommandArgs{
		Command: command,
		UserId:  userID,
	})
	require.Nil(t, appErr)
	require.NotNil(t, response)
	return response
}

func userWithCustomStatus(t *testing.T, userID string, status *model.CustomStatus) *model.User {
	t.Helper()

	user := &model.User{
		Id:    userID,
		Props: model.StringMap{},
	}
	require.NoError(t, user.SetCustomStatus(status))
	return user
}

func newCustomStatusAppError() *model.AppError {
	return model.NewAppError("CustomStatusCommandTest", "test.error", nil, "", http.StatusInternalServerError)
}

func TestExecuteCommandCustomStatusGet(t *testing.T) {
	userID := "user-id"

	t.Run("returns the current custom status", func(t *testing.T) {
		api := &plugintest.API{}
		status := &model.CustomStatus{
			Emoji:    "smile",
			Text:     "In a meeting",
			Duration: "one_hour",
		}
		api.On("GetUser", userID).Return(userWithCustomStatus(t, userID, status), (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status get")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, ":smile:")
		assert.Contains(t, response.Text, "In a meeting")
		assert.Contains(t, response.Text, "one_hour")
		api.AssertExpectations(t)
	})

	t.Run("reports when no custom status is set", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("GetUser", userID).Return(&model.User{Id: userID}, (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status get")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "You have no custom status set.", response.Text)
		api.AssertExpectations(t)
	})

	t.Run("does not report an expired custom status as current", func(t *testing.T) {
		api := &plugintest.API{}
		status := &model.CustomStatus{
			Emoji:     "smile",
			Text:      "Expired status",
			Duration:  "one_hour",
			ExpiresAt: time.Now().Add(-time.Minute),
		}
		api.On("GetUser", userID).Return(userWithCustomStatus(t, userID, status), (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status get")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "You have no custom status set.", response.Text)
		api.AssertExpectations(t)
	})

	t.Run("reports a get user error", func(t *testing.T) {
		api := &plugintest.API{}
		appErr := newCustomStatusAppError()
		api.On("GetUser", userID).Return((*model.User)(nil), appErr).Once()
		api.On("LogError", "Failed to get custom status", "err", mock.Anything).Return().Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status get")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "Failed to get your custom status.", response.Text)
		api.AssertExpectations(t)
	})
}

func TestExecuteCommandCustomStatusUpdate(t *testing.T) {
	userID := "user-id"

	t.Run("updates and returns the current custom status", func(t *testing.T) {
		api := &plugintest.API{}
		expectedStatus := &model.CustomStatus{
			Emoji: "smile",
			Text:  "In a meeting",
		}
		api.On("UpdateUserCustomStatus", userID, mock.MatchedBy(func(status *model.CustomStatus) bool {
			return status.Emoji == expectedStatus.Emoji &&
				status.Text == expectedStatus.Text &&
				status.Duration == "" &&
				status.ExpiresAt.IsZero()
		})).Return((*model.AppError)(nil)).Once()
		api.On("GetUser", userID).Return(userWithCustomStatus(t, userID, expectedStatus), (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update :smile: In a meeting")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, "Custom status updated.")
		assert.Contains(t, response.Text, ":smile:")
		assert.Contains(t, response.Text, "In a meeting")
		api.AssertExpectations(t)
	})

	t.Run("accepts a trailing duration", func(t *testing.T) {
		api := &plugintest.API{}
		status := &model.CustomStatus{
			Emoji:    "calendar",
			Text:     "Out for lunch",
			Duration: "one_hour",
		}
		api.On("UpdateUserCustomStatus", userID, mock.MatchedBy(func(actual *model.CustomStatus) bool {
			remaining := time.Until(actual.ExpiresAt)
			return actual.Emoji == status.Emoji &&
				actual.Text == status.Text &&
				actual.Duration == status.Duration &&
				remaining > 59*time.Minute &&
				remaining <= time.Hour
		})).Return((*model.AppError)(nil)).Once()
		api.On("GetUser", userID).Return(userWithCustomStatus(t, userID, status), (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update calendar Out for lunch one_hour")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, "Custom status updated.")
		api.AssertExpectations(t)
	})

	t.Run("accepts an explicit Go duration", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("UpdateUserCustomStatus", userID, mock.MatchedBy(func(actual *model.CustomStatus) bool {
			remaining := time.Until(actual.ExpiresAt)
			return actual.Emoji == "timer" &&
				actual.Text == "Focus time" &&
				actual.Duration == "date_and_time" &&
				remaining > 44*time.Minute &&
				remaining <= 45*time.Minute
		})).Return((*model.AppError)(nil)).Once()
		status := &model.CustomStatus{Emoji: "timer", Text: "Focus time", Duration: "date_and_time"}
		api.On("GetUser", userID).Return(userWithCustomStatus(t, userID, status), (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update timer Focus time --duration 45m")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, "Custom status updated.")
		api.AssertExpectations(t)
	})

	t.Run("returns usage for missing arguments", func(t *testing.T) {
		api := &plugintest.API{}

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update smile")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, "usage: `/demo custom_status update <emoji> <text...> [duration]`")
		api.AssertExpectations(t)
	})

	t.Run("returns usage for an invalid duration", func(t *testing.T) {
		api := &plugintest.API{}

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update smile Busy --duration forever")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Contains(t, response.Text, "invalid duration `forever`")
		api.AssertExpectations(t)
	})

	t.Run("reports an update error", func(t *testing.T) {
		api := &plugintest.API{}
		appErr := newCustomStatusAppError()
		api.On("UpdateUserCustomStatus", userID, mock.Anything).Return(appErr).Once()
		api.On("LogError", "Failed to update custom status", "err", mock.Anything).Return().Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update smile Busy")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "Failed to update your custom status.", response.Text)
		api.AssertExpectations(t)
	})

	t.Run("reports a fetch error after updating", func(t *testing.T) {
		api := &plugintest.API{}
		appErr := newCustomStatusAppError()
		api.On("UpdateUserCustomStatus", userID, mock.Anything).Return((*model.AppError)(nil)).Once()
		api.On("GetUser", userID).Return((*model.User)(nil), appErr).Once()
		api.On("LogError", "Failed to get custom status after mutation", "err", mock.Anything).Return().Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status update smile Busy")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "The custom status operation succeeded, but the current status could not be fetched.", response.Text)
		api.AssertExpectations(t)
	})
}

func TestExecuteCommandCustomStatusDelete(t *testing.T) {
	userID := "user-id"

	t.Run("removes and returns the current custom status", func(t *testing.T) {
		api := &plugintest.API{}
		api.On("RemoveUserCustomStatus", userID).Return((*model.AppError)(nil)).Once()
		api.On("GetUser", userID).Return(&model.User{Id: userID}, (*model.AppError)(nil)).Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status delete")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "Custom status removed. You have no custom status set.", response.Text)
		api.AssertExpectations(t)
	})

	t.Run("reports a remove error", func(t *testing.T) {
		api := &plugintest.API{}
		appErr := newCustomStatusAppError()
		api.On("RemoveUserCustomStatus", userID).Return(appErr).Once()
		api.On("LogError", "Failed to remove custom status", "err", mock.Anything).Return().Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status delete")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "Failed to remove your custom status.", response.Text)
		api.AssertExpectations(t)
	})

	t.Run("reports a fetch error after removing", func(t *testing.T) {
		api := &plugintest.API{}
		appErr := newCustomStatusAppError()
		api.On("RemoveUserCustomStatus", userID).Return((*model.AppError)(nil)).Once()
		api.On("GetUser", userID).Return((*model.User)(nil), appErr).Once()
		api.On("LogError", "Failed to get custom status after mutation", "err", mock.Anything).Return().Once()

		response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), userID, "/demo custom_status delete")

		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		assert.Equal(t, "The custom status operation succeeded, but the current status could not be fetched.", response.Text)
		api.AssertExpectations(t)
	})
}

func TestExecuteCommandCustomStatusHelp(t *testing.T) {
	api := &plugintest.API{}

	response := executeCustomStatusCommand(t, newCustomStatusTestPlugin(api), "user-id", "/demo custom_status")

	assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
	assert.Contains(t, response.Text, "/demo custom_status get")
	assert.Contains(t, response.Text, "/demo custom_status update <emoji> <text...> [duration]")
	assert.Contains(t, response.Text, "/demo custom_status delete")
	api.AssertExpectations(t)
}

func TestCustomStatusExpiryPreservesSubSecondPrecision(t *testing.T) {
	now := time.Date(2026, time.December, 18, 12, 0, 0, 900_000_000, time.UTC)

	duration, expiresAt, ok := customStatusExpiry("500ms", now)
	require.True(t, ok)
	assert.Equal(t, "date_and_time", duration)
	assert.Equal(t, now.Add(500*time.Millisecond), expiresAt)
	assert.True(t, expiresAt.After(now))

	duration, expiresAt, ok = customStatusExpiry("one_hour", now)
	require.True(t, ok)
	assert.Equal(t, "one_hour", duration)
	assert.Equal(t, now.Add(time.Hour), expiresAt)
}
