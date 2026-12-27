package cfprovision

import (
	"context"
	"errors"

	"officerdashboard/internal/setup/plan"
)

// roleBotToken looks up the Discord role bot's service token by its documented name, only when
// the services application has the bot's path: an install without the bot costs no request. Two
// tokens of that name leave it unknown, so neither is accepted.
func (x *discovery) roleBotToken(ctx context.Context, apps map[string]plan.App) error {
	app := apps[plan.AppServices]
	if !plan.HasRoleBotPath(x.d, app) {
		return nil
	}
	seen, err := byName(ctx, x.api, x.accountPath("/access/service_tokens"), "service token", plan.RoleBotTokenName(x.d), nil)
	var two *AmbiguousError
	if errors.As(err, &two) {
		seen, err = plan.Seen{Unknown: two.Error()}, nil
	}
	app.RoleBotToken = seen
	apps[plan.AppServices] = app
	return err
}
