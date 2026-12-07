package cfsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"officerdashboard/internal/cloudflare"
)

// Prefer an aggregate so a bounded query counts the entire period, rather than
// counting a truncated page of raw firewallEventsAdaptive rows.
var securityDatasets = []string{"firewallEventsAdaptiveGroups", "firewallEventsAdaptiveByTimeGroups"}

const securitySettingsQuery = `query($zone: string!) { viewer { zones(filter: {zoneTag: $zone}) { settings { firewallEventsAdaptiveGroups { enabled } firewallEventsAdaptiveByTimeGroups { enabled } } } } }`

type zoneData struct {
	SecurityEvents string `json:"securityEvents,omitempty"`
	Viewer         struct {
		Zones []map[string]json.RawMessage `json:"zones"`
	} `json:"viewer"`
}

func authorizationDenied(err error) bool {
	var details cloudflare.GraphQLErrors
	return errors.As(err, &details) && details.AuthorizationDenied()
}

func (s *Service) withSecurityEvents(ctx context.Context, traffic json.RawMessage, variables map[string]any) (json.RawMessage, error) {
	var snapshot zoneData
	if err := json.Unmarshal(traffic, &snapshot); err != nil {
		return nil, err
	}
	if len(snapshot.Viewer.Zones) == 0 {
		return nil, errors.New("Cloudflare returned no traffic zone")
	}
	snapshot.SecurityEvents = "unavailable"
	settings, err := s.Client.GraphQL(ctx, securitySettingsQuery, map[string]any{"zone": variables["zone"]})
	if err != nil && !authorizationDenied(err) {
		return nil, err
	}
	if err == nil {
		var configured zoneData
		if err = json.Unmarshal(settings, &configured); err != nil {
			return nil, err
		}
		if len(configured.Viewer.Zones) == 0 {
			return nil, errors.New("Cloudflare returned no settings zone")
		}
		var nodes []map[string]struct {
			Enabled bool `json:"enabled"`
		}
		if err = json.Unmarshal(configured.Viewer.Zones[0]["settings"], &nodes); err != nil {
			return nil, errors.New("Cloudflare returned invalid dataset settings")
		}
		for _, dataset := range securityDatasets {
			if len(nodes) == 0 || !nodes[0][dataset].Enabled {
				continue
			}
			query := fmt.Sprintf(`query($zone: string!, $start: Time!, $end: Time!) { viewer { zones(filter: {zoneTag: $zone}) { %s(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { count } } } }`, dataset)
			raw, queryErr := s.Client.GraphQL(ctx, query, variables)
			if authorizationDenied(queryErr) {
				continue
			}
			if queryErr != nil {
				return nil, queryErr
			}
			var security zoneData
			if err = json.Unmarshal(raw, &security); err != nil {
				return nil, err
			}
			if len(security.Viewer.Zones) == 0 || len(security.Viewer.Zones[0][dataset]) == 0 {
				return nil, errors.New("Cloudflare returned no security dataset")
			}
			// Preserve the existing aggregate key for readers of saved snapshots.
			snapshot.Viewer.Zones[0]["firewallEventsAdaptiveGroups"] = security.Viewer.Zones[0][dataset]
			snapshot.SecurityEvents = "available"
			break
		}
	}
	return json.Marshal(snapshot)
}
