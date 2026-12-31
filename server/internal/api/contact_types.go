package api

import (
	"context"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// contactHues are TAG_HUES in src/core/constants.ts.
var contactHues = []string{"blue", "amber", "teal", "coral", "violet", "green", "pink", "brown", "olive", "slate"}

func (c *Ctx) contactTypesList() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	types, err := c.S.db.Read().ContactTypes(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"items": types})
	return nil
}

func (c *Ctx) contactTypeCreate() error { return c.contactTypeSave(true) }
func (c *Ctx) contactTypeUpdate() error { return c.contactTypeSave(false) }
func (c *Ctx) contactTypeSave(create bool) error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var name, hue validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		name = r.Str("name", validate.S{Req: create, Trim: true, Min: 1, Max: 40})
		hue = r.Str("hue", validate.S{Req: create, Enum: contactHues})
	}); err != nil {
		return err
	}
	ctx, id := c.Context(), c.R.PathValue("id")
	directorWriteHook()
	var out store.ContactType
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if err := c.officerIn(q); err != nil {
			return err
		}
		types, err := q.ContactTypes(ctx)
		if err != nil {
			return err
		}
		now := c.S.nowMs()
		out = store.ContactType{ID: auth.UUID(), CreatedAt: now}
		action, before := "contact_type.created", any(nil)
		if !create {
			old := contactTypeByID(types, id)
			if old == nil {
				return notFoundErr("Contact type not found")
			}
			out, action, before = *old, "contact_type.updated", *old
		}
		if name.Set {
			out.Name = name.V
		}
		if hue.Set {
			out.Hue = hue.V
		}
		if before != nil && out == before {
			return nil
		}
		for _, t := range types {
			if t.ID != out.ID && store.Fold(t.Name) == store.Fold(out.Name) {
				return conflict("There is already a contact type named " + t.Name)
			}
		}
		out.UpdatedAt = now
		if create {
			err = q.InsertContactType(ctx, out)
		} else {
			err = q.UpdateContactType(ctx, out)
		}
		if err != nil {
			return err
		}
		return c.audit(ctx, q, action, "contact_type", out.ID, before, out)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"type": out})
	return nil
}

// contactTypeDelete takes the tag off its contacts; the contacts stay. The audit entry lists them.
func (c *Ctx) contactTypeDelete() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	ctx, id := c.Context(), c.R.PathValue("id")
	directorWriteHook()
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if err := c.officerIn(q); err != nil {
			return err
		}
		types, err := q.ContactTypes(ctx)
		if err != nil {
			return err
		}
		t := contactTypeByID(types, id)
		if t == nil {
			return notFoundErr("Contact type not found")
		}
		if t.Builtin {
			return conflict(t.Name + " is a built-in contact type, so it can't be deleted. It can be renamed and recolored.")
		}
		tagged, err := q.ContactIDsOfType(ctx, id)
		if err != nil {
			return err
		}
		if err := q.DeleteContactType(ctx, id); err != nil {
			return err
		}
		return c.audit(ctx, q, "contact_type.deleted", "contact_type", id, map[string]any{"id": id, "name": t.Name, "hue": t.Hue, "contactIds": tagged}, nil)
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func contactTypeByID(types []store.ContactType, id string) *store.ContactType {
	for i := range types {
		if types[i].ID == id {
			return &types[i]
		}
	}
	return nil
}

// knownContactTypes refuses an id that is no contact type.
func knownContactTypes(ctx context.Context, q *store.Queries, ids []string) error {
	for _, id := range ids {
		if ok, err := q.ContactTypeExists(ctx, id); err != nil {
			return err
		} else if !ok {
			return badRequest("Contact type not found: it may have been deleted")
		}
	}
	return nil
}

// refuseOldContactType names what replaced the fields of older clients. Ignoring them would save a
// contact without its type, or list every contact for a filter that is gone.
func refuseOldContactType(r *validate.Reader, key string) {
	if r.Has(key) || r.Str(key, validate.S{}).Set {
		r.Issues.Add(key, "Replaced by types, a list of contact type ids")
	}
}
