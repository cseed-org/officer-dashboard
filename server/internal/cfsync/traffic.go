package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
)

// Only the whole-period aggregate is supported. By-time datasets can truncate
// the period into a limited page of slices and must not masquerade as totals.
const securitySettingsQuery = `query($zone: string!) { viewer { zones(filter: {zoneTag: $zone}) { settings { firewallEventsAdaptiveGroups { enabled } } } } }`
const securityCountsQuery = `query($zone: string!, $start: Time!, $end: Time!) { viewer { zones(filter: {zoneTag: $zone}) { firewallEventsAdaptiveGroups(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { count } } } }`

type zoneData struct {
	SecurityEvents string `json:"securityEvents,omitempty"`
	Viewer         struct {
		Zones []map[string]json.RawMessage `json:"zones"`
	} `json:"viewer"`
}

func (s *Service) withSecurityEvents(ctx context.Context, traffic json.RawMessage, variables map[string]any) (json.RawMessage, error) {
	var snapshot zoneData
	if err := json.Unmarshal(traffic, &snapshot); err != nil {
		return nil, err
	}
	if len(snapshot.Viewer.Zones) == 0 {
		return nil, errors.New("Cloudflare returned no traffic zone")
	}
	counts, status, err := s.securityEvents(ctx, variables)
	if err != nil {
		// Once traffic succeeds, every optional failure keeps that traffic fresh.
		status = "error"
		log := s.Log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("Cloudflare security events unavailable", "error", err)
	}
	snapshot.SecurityEvents = status
	if status == "available" {
		snapshot.Viewer.Zones[0]["firewallEventsAdaptiveGroups"] = counts
	}
	return json.Marshal(snapshot)
}

func (s *Service) securityEvents(ctx context.Context, variables map[string]any) (json.RawMessage, string, error) {
	settings, err := s.Client.GraphQL(ctx, securitySettingsQuery, map[string]any{"zone": variables["zone"]})
	if err != nil {
		return nil, "", err
	}
	var configured zoneData
	if err = json.Unmarshal(settings, &configured); err != nil {
		return nil, "", err
	}
	if len(configured.Viewer.Zones) == 0 {
		return nil, "", errors.New("Cloudflare returned no settings zone")
	}
	var nodes []map[string]struct {
		Enabled *bool `json:"enabled"`
	}
	if err = json.Unmarshal(configured.Viewer.Zones[0]["settings"], &nodes); err != nil {
		return nil, "", errors.New("Cloudflare returned invalid dataset settings")
	}
	if len(nodes) == 0 || nodes[0]["firewallEventsAdaptiveGroups"].Enabled == nil {
		return nil, "", errors.New("Cloudflare returned no security dataset settings")
	}
	if !*nodes[0]["firewallEventsAdaptiveGroups"].Enabled {
		return nil, "unavailable", nil
	}
	raw, err := s.Client.GraphQL(ctx, securityCountsQuery, variables)
	if err != nil {
		return nil, "", err
	}
	var security zoneData
	if err = json.Unmarshal(raw, &security); err != nil {
		return nil, "", err
	}
	if len(security.Viewer.Zones) == 0 {
		return nil, "", errors.New("Cloudflare returned no security zone")
	}
	counts := security.Viewer.Zones[0]["firewallEventsAdaptiveGroups"]
	if len(counts) == 0 || string(counts) == "null" {
		return nil, "", errors.New("Cloudflare returned no security dataset")
	}
	return counts, "available", nil
}
