package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// errUnconfirmed means Discord took the request but did not name the message it made.
var errUnconfirmed = errors.New("Discord did not confirm message creation")

// postWebhook requests confirmation from Discord and returns only safe diagnostics.
func postWebhook(ctx context.Context, client *http.Client, endpoint string, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid Discord webhook")
	}
	q := req.URL.Query()
	q.Set("wait", "true")
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Content-Type", "application/json")
	if client == nil {
		client = http.DefaultClient
	}
	c := http.Client{
		Transport: client.Transport, Timeout: client.Timeout, Jar: client.Jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := c.Do(req)
	if err != nil {
		return errors.New("Discord webhook request failed")
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("Discord webhook returned HTTP %d", res.StatusCode)
	}
	var message struct{ ID string }
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&message) != nil || message.ID == "" {
		return errUnconfirmed
	}
	return nil
}

// VerifyDelivery exercises the same purchase and operations payloads used by the server.
func VerifyDelivery(ctx context.Context, n Notifier, a *Alerter, link string, enabled func(string) bool) error {
	if !enabled("host.test.purchase") && !enabled("host.test.ops") {
		return nil
	}
	d, ok := n.(*Discord)
	if !ok {
		return errors.New("dashboard webhook is unconfigured")
	}
	var purchase error
	if enabled("host.test.purchase") {
		purchase = d.deliver(ctx, Event{Type: "delivery.test", Number: "TEST", Title: "Dashboard purchase notification delivery test"}, link)
	}
	a.mu.Lock()
	url := a.URL
	a.mu.Unlock()
	var ops error
	if enabled("host.test.ops") {
		ops = a.deliver(ctx, url, "TEST: Dashboard operations alert delivery test.")
	}
	if purchase != nil {
		purchase = fmt.Errorf("purchase notification: %w", purchase)
	}
	if ops != nil {
		ops = fmt.Errorf("operations alert: %w", ops)
	}
	return errors.Join(purchase, ops)
}
