package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const commandCustomStatusHelp = "###### Custom Status Slash Command Help\n" +
	"- `/demo custom_status get` - Show your current custom status.\n" +
	"- `/demo custom_status update <emoji> <text...> [duration]` - Set your custom status. Duration may be `thirty_minutes`, `one_hour`, `four_hours`, `today`, `this_week`, or a Go duration such as `45m`.\n" +
	"- `/demo custom_status delete` - Remove your custom status."

func (p *Plugin) executeCommandDemo(args *model.CommandArgs) *model.CommandResponse {
	fields := strings.Fields(args.Command)
	if len(fields) < 2 || fields[1] != "custom_status" {
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         commandCustomStatusHelp,
		}
	}

	if len(fields) < 3 {
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         commandCustomStatusHelp,
		}
	}

	switch fields[2] {
	case "get":
		if len(fields) != 3 {
			return customStatusHelpResponse()
		}
		return p.executeCommandCustomStatusGet(args)
	case "update":
		return p.executeCommandCustomStatusUpdate(args, fields[3:])
	case "delete":
		if len(fields) != 3 {
			return customStatusHelpResponse()
		}
		return p.executeCommandCustomStatusDelete(args)
	default:
		return customStatusHelpResponse()
	}
}

func customStatusHelpResponse() *model.CommandResponse {
	return &model.CommandResponse{
		ResponseType: model.CommandResponseTypeEphemeral,
		Text:         commandCustomStatusHelp,
	}
}

func (p *Plugin) executeCommandCustomStatusGet(args *model.CommandArgs) *model.CommandResponse {
	status, appErr := p.getCurrentCustomStatus(args.UserId)
	if appErr != nil {
		p.API.LogError("Failed to get custom status", "err", appErr.Error())
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Failed to get your custom status.",
		}
	}

	return &model.CommandResponse{
		ResponseType: model.CommandResponseTypeEphemeral,
		Text:         formatCustomStatus(status),
	}
}

func (p *Plugin) executeCommandCustomStatusUpdate(args *model.CommandArgs, arguments []string) *model.CommandResponse {
	status, err := parseCustomStatusUpdateArguments(arguments, time.Now())
	if err != nil {
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         fmt.Sprintf("%s\n\n%s", err.Error(), commandCustomStatusHelp),
		}
	}

	if appErr := p.API.UpdateUserCustomStatus(args.UserId, status); appErr != nil {
		p.API.LogError("Failed to update custom status", "err", appErr.Error())
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Failed to update your custom status.",
		}
	}

	return p.customStatusMutationResponse(args.UserId, "Custom status updated.")
}

func (p *Plugin) executeCommandCustomStatusDelete(args *model.CommandArgs) *model.CommandResponse {
	if appErr := p.API.RemoveUserCustomStatus(args.UserId); appErr != nil {
		p.API.LogError("Failed to remove custom status", "err", appErr.Error())
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Failed to remove your custom status.",
		}
	}

	return p.customStatusMutationResponse(args.UserId, "Custom status removed.")
}

func (p *Plugin) customStatusMutationResponse(userID, prefix string) *model.CommandResponse {
	status, appErr := p.getCurrentCustomStatus(userID)
	if appErr != nil {
		p.API.LogError("Failed to get custom status after mutation", "err", appErr.Error())
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "The custom status operation succeeded, but the current status could not be fetched.",
		}
	}

	return &model.CommandResponse{
		ResponseType: model.CommandResponseTypeEphemeral,
		Text:         prefix + " " + formatCustomStatus(status),
	}
}

func (p *Plugin) getCurrentCustomStatus(userID string) (*model.CustomStatus, *model.AppError) {
	// The plugin API does not expose a custom-status getter directly. The custom
	// status is stored on the user object returned by GetUser.
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return nil, appErr
	}
	return user.GetCustomStatus(), nil
}

func parseCustomStatusUpdateArguments(arguments []string, now time.Time) (*model.CustomStatus, error) {
	duration := ""
	positional := make([]string, 0, len(arguments))

	for i := 0; i < len(arguments); i++ {
		argument := arguments[i]
		switch {
		case argument == "--duration":
			if i+1 >= len(arguments) {
				return nil, fmt.Errorf("missing value for `--duration`")
			}
			if duration != "" {
				return nil, fmt.Errorf("duration specified more than once")
			}
			duration = arguments[i+1]
			i++
		case strings.HasPrefix(argument, "--duration="):
			if duration != "" {
				return nil, fmt.Errorf("duration specified more than once")
			}
			duration = strings.TrimPrefix(argument, "--duration=")
		default:
			positional = append(positional, argument)
		}
	}

	if duration == "" && len(positional) >= 3 {
		if _, _, ok := customStatusExpiry(positional[len(positional)-1], now); ok {
			duration = positional[len(positional)-1]
			positional = positional[:len(positional)-1]
		}
	}

	if len(positional) < 2 {
		return nil, fmt.Errorf("usage: `/demo custom_status update <emoji> <text...> [duration]`")
	}

	emoji := strings.Trim(positional[0], ":")
	text := strings.TrimSpace(strings.Join(positional[1:], " "))
	if emoji == "" || text == "" {
		return nil, fmt.Errorf("both an emoji and status text are required")
	}

	status := &model.CustomStatus{
		Emoji: emoji,
		Text:  text,
	}
	if duration != "" {
		canonicalDuration, expiresAt, ok := customStatusExpiry(duration, now)
		if !ok {
			return nil, fmt.Errorf("invalid duration `%s`; use `thirty_minutes`, `one_hour`, `four_hours`, `today`, `this_week`, or a Go duration such as `45m`", duration)
		}
		status.Duration = canonicalDuration
		status.ExpiresAt = expiresAt
	}

	return status, nil
}

func customStatusExpiry(duration string, now time.Time) (string, time.Time, bool) {
	switch duration {
	case "thirty_minutes":
		return duration, now.Add(30 * time.Minute), true
	case "one_hour":
		return duration, now.Add(time.Hour), true
	case "four_hours":
		return duration, now.Add(4 * time.Hour), true
	case "today":
		return duration, startOfDay(now.AddDate(0, 0, 1)), true
	case "this_week":
		daysUntilNextSunday := (7 - int(now.Weekday())) % 7
		if daysUntilNextSunday == 0 {
			daysUntilNextSunday = 7
		}
		return duration, startOfDay(now.AddDate(0, 0, daysUntilNextSunday)), true
	case "date_and_time":
		return "", time.Time{}, false
	}

	if parsed, err := time.ParseDuration(duration); err == nil && parsed > 0 {
		return "date_and_time", now.Add(parsed), true
	}
	return "", time.Time{}, false
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func customStatusExpired(status *model.CustomStatus, now time.Time) bool {
	return !status.ExpiresAt.IsZero() && !status.ExpiresAt.After(now)
}

func formatCustomStatus(status *model.CustomStatus) string {
	if status == nil || (status.Emoji == "" && status.Text == "") || customStatusExpired(status, time.Now()) {
		return "You have no custom status set."
	}

	parts := make([]string, 0, 2)
	if status.Emoji != "" {
		parts = append(parts, fmt.Sprintf(":%s:", status.Emoji))
	}
	if status.Text != "" {
		parts = append(parts, status.Text)
	}

	message := fmt.Sprintf("Your current custom status is %s.", strings.Join(parts, " "))
	if status.Duration != "" {
		message += fmt.Sprintf(" Duration: `%s`.", status.Duration)
	}
	if !status.ExpiresAt.IsZero() {
		message += fmt.Sprintf(" Expires at `%s`.", status.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return message
}
