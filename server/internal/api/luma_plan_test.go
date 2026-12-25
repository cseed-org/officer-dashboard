package api

import "testing"

func TestLumaPlanPermissionBeforeValidation(t *testing.T) {
	t.Parallel()
	e, _, _ := lumaEnv(t)
	expectStatus(t, "invalid plan without permission", e.do("PUT", lumaSettingsPath, map[string]any{"plan": "invalid"}, e.officer()), 403)
}
