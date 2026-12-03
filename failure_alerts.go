package keeperhub

import (
	"context"
	"net/http"
)

// FailureAlerts is a workflow's failure alert settings.
type FailureAlerts struct {
	WorkflowID string `json:"workflowId"`
	// Applies is false for a workflow that only runs by hand.
	Applies   bool `json:"applies"`
	CanManage bool `json:"canManage"`
	// Version must be sent back on update; a stale one is refused with a 409.
	Version  int                  `json:"version"`
	Override FailureAlertOverride `json:"override"`
}

// FailureAlertOverride is the workflow's own settings; null fields follow the organization.
type FailureAlertOverride struct {
	Threshold        *int `json:"threshold"`
	TimeLimitMinutes *int `json:"timeLimitMinutes"`
	// RecipientUserIDs is nil when following the organization; a custom list may gain fallback managers.
	RecipientUserIDs  []string              `json:"recipientUserIds"`
	CustomChannels    bool                  `json:"customChannels"`
	Channels          []FailureAlertChannel `json:"channels"`
	PausedUntil       *string               `json:"pausedUntil"`
	PauseUntilSuccess bool                  `json:"pauseUntilSuccess"`
	PauseReason       *string               `json:"pauseReason"`
	DisableWorkflow   bool                  `json:"disableWorkflow"`
}

// FailureAlertChannel is a chat or PagerDuty destination for failure alerts.
type FailureAlertChannel struct {
	ID            string `json:"id,omitempty"`
	Kind          string `json:"kind,omitempty"`
	IntegrationID string `json:"integrationId"`
	Destination   string `json:"destination"`
	// Role is "always" or "backup" (sent only when another channel failed).
	Role string `json:"role"`
}

// FailureAlertsInput replaces a workflow's override; nil and zero fields follow the organization.
type FailureAlertsInput struct {
	Version   int  `json:"version"`
	Threshold *int `json:"threshold"`
	// TimeLimitMinutes of 0 turns the time limit off for this workflow.
	TimeLimitMinutes *int `json:"timeLimitMinutes"`
	// RecipientUserIDs of nil follows the organization's list.
	RecipientUserIDs []string `json:"recipientUserIds"`
	// CustomChannels false follows the organization's channels and removes
	// the workflow's own.
	CustomChannels bool `json:"customChannels"`
	// Channels is read only when CustomChannels is true: nil is left out of
	// the request and keeps the workflow's own channels as they are, an empty
	// slice removes them all, and a list replaces them.
	Channels          []FailureAlertChannel `json:"channels,omitzero"`
	PausedUntil       *string               `json:"pausedUntil,omitempty"`
	PauseUntilSuccess bool                  `json:"pauseUntilSuccess"`
	PauseReason       string                `json:"pauseReason,omitempty"`
	DisableWorkflow   bool                  `json:"disableWorkflow"`
}

func failureAlertsPath(workflowID string) (string, error) {
	escaped, err := escapeID(workflowID)
	if err != nil {
		return "", err
	}
	return "/api/workflows/" + escaped + "/failure-alerts", nil
}

// GetFailureAlerts returns a workflow's failure alert settings.
func (c *Client) GetFailureAlerts(ctx context.Context, workflowID string, opts ...RequestOption) (*FailureAlerts, error) {
	path, err := failureAlertsPath(workflowID)
	if err != nil {
		return nil, err
	}
	var out FailureAlerts
	if _, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateFailureAlerts saves a workflow's override and returns the new settings.
// It fails with a 409 *APIError, which IsConflict reports, when Version no
// longer matches the server's or a channel is already in the list. The PUT is
// not retried after a server error.
func (c *Client) UpdateFailureAlerts(ctx context.Context, workflowID string, in FailureAlertsInput, opts ...RequestOption) (*FailureAlerts, error) {
	path, err := failureAlertsPath(workflowID)
	if err != nil {
		return nil, err
	}
	var out FailureAlerts
	if _, err := c.DoJSON(ctx, http.MethodPut, path, in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// OrgFailureAlerts is an organization's failure alert settings, which every
// workflow follows unless it overrides them.
type OrgFailureAlerts struct {
	// IsDefault is true until an owner or admin first saves the settings.
	IsDefault bool `json:"isDefault"`
	Threshold int  `json:"threshold"`
	// TimeLimitMinutes is nil when the time limit is off.
	TimeLimitMinutes *int `json:"timeLimitMinutes"`
	RemindDaily      bool `json:"remindDaily"`
	NotifyRecovery   bool `json:"notifyRecovery"`
	// RecipientUserIDs is who is emailed: the chosen members, or the owners
	// when nobody chose, which RecipientsAreDefault reports.
	RecipientUserIDs     []string              `json:"recipientUserIds"`
	RecipientsAreDefault bool                  `json:"recipientsAreDefault"`
	Channels             []FailureAlertChannel `json:"channels"`
	// Members are the organization's members, to choose recipients from.
	Members []FailureAlertMember `json:"members"`
	// Connections are the integrations a channel can use.
	Connections []FailureAlertConnection `json:"connections"`
	CanManage   bool                     `json:"canManage"`
	// Version must be sent back on update; a stale one is refused with a 409.
	Version int `json:"version"`
}

// FailureAlertMember is an organization member who can receive failure alerts.
type FailureAlertMember struct {
	UserID string `json:"userId"`
	Role   string `json:"role"`
	// Email is personal data and may be masked; do not persist it.
	Email *string `json:"email"`
	Name  *string `json:"name"`
	// Reachable is false for a member mail cannot reach yet.
	Reachable bool `json:"reachable"`
}

// FailureAlertConnection is an integration a failure alert channel can send through.
type FailureAlertConnection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is "slack", "discord", "telegram" or "pagerduty".
	Kind string `json:"kind"`
}

// OrgFailureAlertsInput replaces an organization's failure alert settings.
type OrgFailureAlertsInput struct {
	Version int `json:"version"`
	// Threshold is the number of failed runs in a row that raise an alert, 1 to 20.
	Threshold int `json:"threshold"`
	// TimeLimitMinutes is 60, 360 or 1440; nil or 0 turns the time limit off.
	TimeLimitMinutes *int `json:"timeLimitMinutes"`
	// RemindDaily and NotifyRecovery of nil keep the stored value.
	RemindDaily    *bool `json:"remindDaily,omitempty"`
	NotifyRecovery *bool `json:"notifyRecovery,omitempty"`
	// RecipientUserIDs must name at least one member, including an owner or
	// admin mail can reach.
	RecipientUserIDs []string `json:"recipientUserIds"`
	// Channels of nil is left out of the request and keeps the channels as
	// they are, an empty slice removes them all, and a list replaces them.
	// The server checks each new channel before saving it.
	Channels []FailureAlertChannel `json:"channels,omitzero"`
}

func orgFailureAlertsPath(organizationID string) (string, error) {
	escaped, err := escapeID(organizationID)
	if err != nil {
		return "", err
	}
	return "/api/organizations/" + escaped + "/failure-alerts", nil
}

// GetOrgFailureAlerts returns an organization's failure alert settings. An
// API key reads only its own organization (403 otherwise), and an
// organization without failure alerts gets a 404.
func (c *Client) GetOrgFailureAlerts(ctx context.Context, organizationID string, opts ...RequestOption) (*OrgFailureAlerts, error) {
	path, err := orgFailureAlertsPath(organizationID)
	if err != nil {
		return nil, err
	}
	var out OrgFailureAlerts
	if _, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateOrgFailureAlerts saves an organization's settings and returns the new
// ones; only owners and admins may. It fails with a 409 *APIError, which
// IsConflict reports, when Version no longer matches the server's, and also
// when a concurrent save added the same channel. Neither 409 carries a stable
// code, so do not re-read and retry on every 409: compare the fresh settings
// with the intended ones first. The PUT is not retried after a server error.
func (c *Client) UpdateOrgFailureAlerts(ctx context.Context, organizationID string, in OrgFailureAlertsInput, opts ...RequestOption) (*OrgFailureAlerts, error) {
	path, err := orgFailureAlertsPath(organizationID)
	if err != nil {
		return nil, err
	}
	var out OrgFailureAlerts
	if _, err := c.DoJSON(ctx, http.MethodPut, path, in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}
