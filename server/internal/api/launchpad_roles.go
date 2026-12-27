package api

// launchpadRoles tells the Discord bot who gets the builder and mentor roles. It writes nothing,
// not even the token's last use.
func (c *Ctx) launchpadRoles() error {
	if _, err := c.authenticateToken("bot:launchpad-roles"); err != nil {
		return err
	}
	roles, err := c.S.db.Read().LaunchpadRoles(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"roles": roles})
	return nil
}
