// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openriti-platform/openriti/internal/observer/api/gen"
	"github.com/openriti-platform/openriti/internal/observer/store/alertentry"
	"github.com/openriti-platform/openriti/internal/observer/store/incidententry"
)

func TestAlertServiceQueryAlerts(t *testing.T) {
	t.Parallel()

	notificationChannelsJSON := `["email-main"]`

	fakeStore := &fakeAlertEntryStore{
		entries: []alertentry.AlertEntry{
			{
				ID:                   "a-1",
				Timestamp:            "2026-03-07T10:20:30Z",
				IncidentEnabled:      true,
				AlertRuleName:        "high-errors",
				AlertRuleCRName:      "rule-cr",
				AlertRuleCRNamespace: "obs-ns",
				AlertValue:           "12",
				NamespaceName:        "team-a",
				ProjectName:          "project-a",
				ComponentName:        "component-a",
				EnvironmentName:      "dev",
				ProjectID:            "b2c3d4e5-6789-01bc-def0-234567890abc",
				ComponentID:          "a1b2c3d4-5678-90ab-cdef-1234567890ab",
				EnvironmentID:        "d4e5f6a7-8901-23de-f012-4567890abcde",
				Severity:             "critical",
				Description:          "Errors too high",
				NotificationChannels: notificationChannelsJSON,
				SourceType:           "log",
				SourceQuery:          "level=error",
				ConditionOperator:    "gt",
				ConditionThreshold:   10,
				ConditionWindow:      "5m0s",
				ConditionInterval:    "1m0s",
			},
		},
		total: 1,
	}

	svc := &AlertService{
		alertEntryStore: fakeStore,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	req := gen.AlertsQueryRequest{
		StartTime: time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 3, 7, 11, 0, 0, 0, time.UTC),
		SearchScope: gen.ComponentSearchScope{
			Namespace: "team-a",
		},
	}
	resp, err := svc.QueryAlerts(context.Background(), req)
	if err != nil {
		t.Fatalf("query alerts failed: %v", err)
	}

	// Assert that query parameters were translated correctly
	gotParams := fakeStore.lastQueryParams
	if gotParams.NamespaceName != "team-a" {
		t.Fatalf("expected namespace %q, got %q", "team-a", gotParams.NamespaceName)
	}
	if gotParams.StartTime != "2026-03-07T10:00:00Z" {
		t.Fatalf("expected startTime %q, got %q", "2026-03-07T10:00:00Z", gotParams.StartTime)
	}
	if gotParams.EndTime != "2026-03-07T11:00:00Z" {
		t.Fatalf("expected endTime %q, got %q", "2026-03-07T11:00:00Z", gotParams.EndTime)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	out := string(raw)
	for _, expected := range []string{"high-errors", "email-main", "critical", "\"incidentEnabled\":true", "\"total\":1"} {
		if !strings.Contains(out, expected) {
			t.Fatalf("expected %q in response: %s", expected, out)
		}
	}
}

// TestAlertsQueryResponseWireShape pins the parts of the alerts response that
// building gen.Alert directly could get wrong, and that the populated fixture
// above does not exercise.
//
// Each case is a coercion whose absence changes bytes for clients without
// failing schema validation, so only a byte-level assertion catches it.
func TestAlertsQueryResponseWireShape(t *testing.T) {
	t.Parallel()

	fakeStore := &fakeAlertEntryStore{
		entries: []alertentry.AlertEntry{
			{
				ID:            "a-1",
				Timestamp:     "2026-03-07T10:20:30Z",
				NamespaceName: "team-a",
				// No notification channels: the field must stay absent, not
				// serialize as [].
				NotificationChannels: "",
				// Not a UUID. It must be dropped rather than emitted as the
				// zero UUID.
				ProjectID: "not-a-uuid",
			},
		},
		total: 1,
	}

	svc := &AlertService{
		alertEntryStore: fakeStore,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	resp, err := svc.QueryAlerts(context.Background(), gen.AlertsQueryRequest{
		StartTime:   time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 3, 7, 11, 0, 0, 0, time.UTC),
		SearchScope: gen.ComponentSearchScope{Namespace: "team-a"},
	})
	if err != nil {
		t.Fatalf("query alerts failed: %v", err)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	out := string(raw)

	// gen.Alert.Metadata is a pointer with omitempty, so leaving it nil would
	// drop the key rather than emit it empty.
	if !strings.Contains(out, `"metadata"`) {
		t.Errorf("metadata must be present even when empty: %s", out)
	}
	if strings.Contains(out, `"notificationChannels"`) {
		t.Errorf("notificationChannels must be absent when there are none, not []: %s", out)
	}
	if strings.Contains(out, `"projectUid"`) {
		t.Errorf("an unparseable projectUid must be dropped: %s", out)
	}
	if strings.Contains(out, "00000000-0000-0000-0000-000000000000") {
		t.Errorf("the zero UUID must never reach the wire: %s", out)
	}
}

// TestAlertsQueryResponseEmptyList pins `"alerts":[]` for a zero-result query:
// the key must be present with an empty array, never absent.
func TestAlertsQueryResponseEmptyList(t *testing.T) {
	t.Parallel()

	svc := &AlertService{
		alertEntryStore: &fakeAlertEntryStore{entries: nil, total: 0},
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	resp, err := svc.QueryAlerts(context.Background(), gen.AlertsQueryRequest{
		StartTime:   time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 3, 7, 11, 0, 0, 0, time.UTC),
		SearchScope: gen.ComponentSearchScope{Namespace: "team-a"},
	})
	if err != nil {
		t.Fatalf("query alerts failed: %v", err)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	if !strings.Contains(string(raw), `"alerts":[]`) {
		t.Errorf(`expected "alerts":[] for an empty result: %s`, raw)
	}
}

func TestAlertServiceQueryIncidents(t *testing.T) {
	t.Parallel()

	fakeStore := &fakeIncidentEntryStore{
		entries: []incidententry.IncidentEntry{
			{
				ID:                    "inc-1",
				AlertID:               "a-1",
				Timestamp:             "2026-03-07T10:20:30Z",
				Status:                incidententry.StatusActive,
				TriggerAiRca:          true,
				TriggerAiCostAnalysis: false,
				TriggeredAt:           "2026-03-07T10:20:30Z",
				Description:           "Investigate error spike",
				NamespaceName:         "team-a",
				ProjectName:           "project-a",
				ComponentName:         "component-a",
				EnvironmentName:       "dev",
				ProjectID:             "b2c3d4e5-6789-01bc-def0-234567890abc",
				ComponentID:           "a1b2c3d4-5678-90ab-cdef-1234567890ab",
				EnvironmentID:         "d4e5f6a7-8901-23de-f012-4567890abcde",
			},
		},
		total: 1,
	}

	svc := &AlertService{
		incidentEntryStore: fakeStore,
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	req := gen.IncidentsQueryRequest{
		StartTime: time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 3, 7, 11, 0, 0, 0, time.UTC),
		SearchScope: gen.ComponentSearchScope{
			Namespace: "team-a",
		},
	}
	resp, err := svc.QueryIncidents(context.Background(), req)
	if err != nil {
		t.Fatalf("query incidents failed: %v", err)
	}

	// Assert that query parameters were translated correctly
	gotParams := fakeStore.lastQueryParams
	if gotParams.NamespaceName != "team-a" {
		t.Fatalf("expected namespace %q, got %q", "team-a", gotParams.NamespaceName)
	}
	if gotParams.StartTime != "2026-03-07T10:00:00Z" {
		t.Fatalf("expected startTime %q, got %q", "2026-03-07T10:00:00Z", gotParams.StartTime)
	}
	if gotParams.EndTime != "2026-03-07T11:00:00Z" {
		t.Fatalf("expected endTime %q, got %q", "2026-03-07T11:00:00Z", gotParams.EndTime)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	out := string(raw)
	for _, expected := range []string{"inc-1", "a-1", "active", "\"total\":1"} {
		if !strings.Contains(out, expected) {
			t.Fatalf("expected %q in response: %s", expected, out)
		}
	}
}

func TestAlertServiceUpdateIncident(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	updatedEntry := incidententry.IncidentEntry{
		ID:                    "inc-1",
		AlertID:               "a-1",
		Timestamp:             "2026-03-07T10:20:30Z",
		Status:                incidententry.StatusAcknowledged,
		TriggerAiRca:          true,
		TriggerAiCostAnalysis: false,
		TriggeredAt:           "2026-03-07T10:20:30Z",
		AcknowledgedAt:        "2026-03-07T10:21:00Z",
		Description:           "Updated description",
		Notes:                 "Updated notes",
		NamespaceName:         "team-a",
		ProjectName:           "project-a",
		ComponentName:         "component-a",
		EnvironmentName:       "dev",
		ProjectID:             "b2c3d4e5-6789-01bc-def0-234567890abc",
		ComponentID:           "a1b2c3d4-5678-90ab-cdef-1234567890ab",
		EnvironmentID:         "d4e5f6a7-8901-23de-f012-4567890abcde",
	}

	fakeStore := &fakeIncidentEntryStore{
		updateEntry: updatedEntry,
	}

	svc := &AlertService{
		incidentEntryStore: fakeStore,
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	note := "Updated notes"
	desc := "Updated description"
	req := gen.IncidentPutRequest{
		Status:      gen.Acknowledged,
		Notes:       &note,
		Description: &desc,
	}

	resp, err := svc.UpdateIncident(ctx, "inc-1", req)
	if err != nil {
		t.Fatalf("UpdateIncident failed: %v", err)
	}

	if fakeStore.lastUpdateID != "inc-1" {
		t.Fatalf("expected lastUpdateID=inc-1, got %s", fakeStore.lastUpdateID)
	}
	if fakeStore.lastUpdateStatus != string(gen.Acknowledged) {
		t.Fatalf("expected lastUpdateStatus=%s, got %s", gen.Acknowledged, fakeStore.lastUpdateStatus)
	}
	if fakeStore.lastUpdateNotes == nil || *fakeStore.lastUpdateNotes != note {
		t.Fatalf("expected lastUpdateNotes=%q, got %v", note, fakeStore.lastUpdateNotes)
	}
	if fakeStore.lastUpdateDesc == nil || *fakeStore.lastUpdateDesc != desc {
		t.Fatalf("expected lastUpdateDesc=%q, got %v", desc, fakeStore.lastUpdateDesc)
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	out := string(raw)
	for _, expected := range []string{`"incidentId":"inc-1"`, `"alertId":"a-1"`, `"status":"acknowledged"`, `"incidentTriggerAiRca":true`, `"notes":"Updated notes"`, `"description":"Updated description"`} {
		if !strings.Contains(out, expected) {
			t.Fatalf("expected %q in response: %s", expected, out)
		}
	}
}

func TestUpdateIncident_PreservesOmittedFields(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Fake returns entry with existing notes/description (simulating preserve semantics)
	preservedNotes := "existing-notes"
	preservedDesc := "existing-description"
	fakeStore := &fakeIncidentEntryStore{
		updateEntry: incidententry.IncidentEntry{
			ID:                    "inc-1",
			AlertID:               "a-1",
			Timestamp:             "2026-03-07T10:20:30Z",
			Status:                incidententry.StatusAcknowledged,
			TriggerAiRca:          true,
			TriggerAiCostAnalysis: false,
			TriggeredAt:           "2026-03-07T10:20:30Z",
			AcknowledgedAt:        "2026-03-07T10:21:00Z",
			Notes:                 preservedNotes,
			Description:           preservedDesc,
			NamespaceName:         "team-a",
			ProjectName:           "project-a",
			ComponentName:         "component-a",
			EnvironmentName:       "dev",
			ProjectID:             "b2c3d4e5-6789-01bc-def0-234567890abc",
			ComponentID:           "a1b2c3d4-5678-90ab-cdef-1234567890ab",
			EnvironmentID:         "d4e5f6a7-8901-23de-f012-4567890abcde",
		},
	}

	svc := &AlertService{
		incidentEntryStore: fakeStore,
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	// Request with only status - no Notes, no Description
	req := gen.IncidentPutRequest{
		Status: gen.Acknowledged,
	}

	resp, err := svc.UpdateIncident(ctx, "inc-1", req)
	if err != nil {
		t.Fatalf("UpdateIncident failed: %v", err)
	}

	// Store should have been called with nil for notes and description
	if fakeStore.lastUpdateNotes != nil {
		t.Fatalf("expected lastUpdateNotes=nil when omitted, got %q", *fakeStore.lastUpdateNotes)
	}
	if fakeStore.lastUpdateDesc != nil {
		t.Fatalf("expected lastUpdateDesc=nil when omitted, got %q", *fakeStore.lastUpdateDesc)
	}

	// Response should contain preserved values from store
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	out := string(raw)
	for _, expected := range []string{`"notes":"existing-notes"`, `"description":"existing-description"`} {
		if !strings.Contains(out, expected) {
			t.Fatalf("expected %q in response: %s", expected, out)
		}
	}
}

type fakeAlertEntryStore struct {
	entries         []alertentry.AlertEntry
	total           int
	lastQueryParams alertentry.QueryParams

	mu         sync.Mutex
	deliveries map[string]map[string]alertentry.NotificationDelivery // alert ID, then channel
	// failRecords is how many of the next RecordNotificationDelivery calls fail.
	failRecords int
	records     int
}

func (f *fakeAlertEntryStore) Initialize(context.Context) error { return nil }
func (f *fakeAlertEntryStore) WriteAlertEntry(context.Context, *alertentry.AlertEntry) (string, error) {
	return "", nil
}
func (f *fakeAlertEntryStore) QueryAlertEntries(_ context.Context, params alertentry.QueryParams) ([]alertentry.AlertEntry, int, error) {
	f.lastQueryParams = params
	return f.entries, f.total, nil
}
func (f *fakeAlertEntryStore) HasRecentAlert(context.Context, string, string, string, time.Time) (bool, error) {
	return false, nil
}
func (f *fakeAlertEntryStore) Close() error { return nil }

func (f *fakeAlertEntryStore) RecordNotificationDelivery(_ context.Context, d alertentry.NotificationDelivery) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records++
	if f.failRecords > 0 {
		f.failRecords--
		return errors.New("database is locked")
	}
	if f.deliveries == nil {
		f.deliveries = map[string]map[string]alertentry.NotificationDelivery{}
	}
	if f.deliveries[d.AlertID] == nil {
		f.deliveries[d.AlertID] = map[string]alertentry.NotificationDelivery{}
	}
	if existing, ok := f.deliveries[d.AlertID][d.Channel]; ok {
		d.CreatedAt = existing.CreatedAt
	}
	f.deliveries[d.AlertID][d.Channel] = d
	return nil
}

func (f *fakeAlertEntryStore) QueryNotificationDeliveries(_ context.Context, alertIDs []string) (map[string][]alertentry.NotificationDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := map[string][]alertentry.NotificationDelivery{}
	for _, id := range alertIDs {
		for _, d := range f.deliveries[id] {
			result[id] = append(result[id], d)
		}
	}
	return result, nil
}

func (f *fakeAlertEntryStore) FailStaleNotificationDeliveries(_ context.Context, cutoff time.Time, reason string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, byChannel := range f.deliveries {
		for ch, d := range byChannel {
			if d.Status == alertentry.DeliveryStatusPending && d.CreatedAt.Before(cutoff) {
				d.Status, d.Reason = alertentry.DeliveryStatusFailed, reason
				byChannel[ch] = d
				n++
			}
		}
	}
	return n, nil
}

// delivery returns the recorded delivery of an alert's channel.
func (f *fakeAlertEntryStore) delivery(alertID, channel string) (alertentry.NotificationDelivery, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.deliveries[alertID][channel]
	return d, ok
}

type fakeIncidentEntryStore struct {
	entries          []incidententry.IncidentEntry
	total            int
	lastQueryParams  incidententry.QueryParams
	updateEntry      incidententry.IncidentEntry
	updateErr        error
	lastUpdateID     string
	lastUpdateStatus string
	lastUpdateNotes  *string
	lastUpdateDesc   *string
	getEntry         incidententry.IncidentEntry
	getErr           error
	lastGetID        string
}

func (f *fakeIncidentEntryStore) Initialize(context.Context) error { return nil }
func (f *fakeIncidentEntryStore) WriteIncidentEntry(context.Context, *incidententry.IncidentEntry) (string, error) {
	return "", nil
}
func (f *fakeIncidentEntryStore) QueryIncidentEntries(_ context.Context, params incidententry.QueryParams) ([]incidententry.IncidentEntry, int, error) {
	f.lastQueryParams = params
	return f.entries, f.total, nil
}
func (f *fakeIncidentEntryStore) GetIncidentEntry(_ context.Context, id string) (incidententry.IncidentEntry, error) {
	f.lastGetID = id
	if f.getErr != nil {
		return incidententry.IncidentEntry{}, f.getErr
	}
	return f.getEntry, nil
}
func (f *fakeIncidentEntryStore) UpdateIncidentEntry(_ context.Context, id string, status string, notes, description *string, _ time.Time) (incidententry.IncidentEntry, error) {
	f.lastUpdateID = id
	f.lastUpdateStatus = status
	f.lastUpdateNotes = notes
	f.lastUpdateDesc = description
	if f.updateErr != nil {
		return incidententry.IncidentEntry{}, f.updateErr
	}
	return f.updateEntry, nil
}
func (f *fakeIncidentEntryStore) Close() error { return nil }

func TestAlertServiceQueryAlerts_NotificationDeliveries(t *testing.T) {
	t.Parallel()

	fakeStore := &fakeAlertEntryStore{
		entries: []alertentry.AlertEntry{
			{ID: "with-deliveries", Timestamp: "2026-03-07T10:20:30Z", NotificationChannels: `["slack","email"]`},
			{ID: "before-deliveries", Timestamp: "2026-03-07T10:10:30Z", NotificationChannels: `["slack"]`},
		},
		total: 2,
	}
	attempted := time.Date(2026, 3, 7, 10, 20, 35, 0, time.UTC)
	ctx := context.Background()
	if err := fakeStore.RecordNotificationDelivery(ctx, alertentry.NotificationDelivery{
		AlertID: "with-deliveries", Channel: "slack", Status: alertentry.DeliveryStatusSent, Attempts: 1, LastAttemptAt: attempted,
	}); err != nil {
		t.Fatal(err)
	}
	if err := fakeStore.RecordNotificationDelivery(ctx, alertentry.NotificationDelivery{
		AlertID: "with-deliveries", Channel: "email", Status: alertentry.DeliveryStatusFailed, Reason: "smtp_temporary",
		Attempts: 3, LastAttemptAt: attempted,
	}); err != nil {
		t.Fatal(err)
	}

	svc := &AlertService{alertEntryStore: fakeStore, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	resp, err := svc.QueryAlerts(ctx, gen.AlertsQueryRequest{
		StartTime:   time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 3, 7, 11, 0, 0, 0, time.UTC),
		SearchScope: gen.ComponentSearchScope{Namespace: "team-a"},
	})
	if err != nil {
		t.Fatalf("query alerts failed: %v", err)
	}
	alerts := *resp.Alerts
	if len(alerts) != 2 {
		t.Fatalf("expected 2 alerts, got %d", len(alerts))
	}

	if alerts[0].NotificationDeliveries == nil || len(*alerts[0].NotificationDeliveries) != 2 {
		t.Fatalf("expected 2 deliveries on the first alert, got %v", alerts[0].NotificationDeliveries)
	}
	byChannel := map[string]gen.NotificationDelivery{}
	for _, d := range *alerts[0].NotificationDeliveries {
		byChannel[d.Channel] = d
	}
	slack, email := byChannel["slack"], byChannel["email"]
	if slack.Status != gen.Sent || slack.Reason != nil || slack.Attempts != 1 ||
		slack.LastAttemptAt == nil || !slack.LastAttemptAt.Equal(attempted) {
		t.Errorf("unexpected slack delivery: %+v", slack)
	}
	if email.Status != gen.Failed || email.Reason == nil || *email.Reason != "smtp_temporary" || email.Attempts != 3 {
		t.Errorf("unexpected email delivery: %+v", email)
	}
	if alerts[1].NotificationDeliveries != nil {
		t.Errorf("an alert fired before delivery results were recorded has none, got %v", *alerts[1].NotificationDeliveries)
	}
}
