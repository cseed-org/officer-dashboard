package api

// launchpadRoles tells the Discord bot who gets the builder and mentor roles. It writes
// nothing but the token's last use.
func (c *Ctx) launchpadRoles() error {
	t, err := c.authenticateToken("bot:launchpad-roles")
	if err != nil {
		return err
	}
	c.tokenUsed(t)
	roles, err := c.S.db.Read().LaunchpadRoles(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"roles": roles})
	return nil
}
