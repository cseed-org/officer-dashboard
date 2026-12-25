package cfprovision

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// redactor removes every secret the run has seen from progress output and errors.
type redactor struct {
	w       io.Writer
	secrets []string
}

func (r *redactor) add(s string) {
	if len(s) >= 8 {
		r.secrets = append(r.secrets, s)
	}
}

func (r *redactor) scrub(s string) string {
	for _, sec := range r.secrets {
		s = strings.ReplaceAll(s, sec, "[redacted]")
	}
	return s
}

func (r *redactor) Write(p []byte) (int, error) {
	if r.w == nil {
		return len(p), nil
	}
	if _, err := io.WriteString(r.w, r.scrub(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// scrubErr returns err with every secret the run saw removed from it and from every
// error it wraps, so that neither printing it nor unwrapping it (errors.As, errors.Unwrap)
// can reach a secret. A setup error type is returned as a scrubbed copy of the same type,
// so errors.As still works; a wrapping error is rebuilt around its scrubbed cause; any
// other error whose text holds a secret becomes a plain error with the text scrubbed.
func (r *redactor) scrubErr(err error) error {
	if err == nil || len(r.secrets) == 0 {
		return err
	}
	if c, ok := r.scrubStruct(err); ok {
		return c
	}
	msg := err.Error()
	if u := errors.Unwrap(err); u != nil && strings.HasSuffix(msg, u.Error()) {
		return fmt.Errorf("%s%w", r.scrub(strings.TrimSuffix(msg, u.Error())), r.scrubErr(u))
	}
	if clean := r.scrub(msg); clean != msg {
		return errors.New(clean)
	}
	return err
}

// scrubStruct copies an error that is a pointer to a struct with only exported fields,
// scrubbing its strings, string slices and wrapped errors. It reports false for any
// other error, or when the copy still prints a secret.
func (r *redactor) scrubStruct(err error) (error, bool) {
	v := reflect.ValueOf(err)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, false
	}
	cp := reflect.New(v.Elem().Type())
	cp.Elem().Set(v.Elem())
	errType := reflect.TypeOf((*error)(nil)).Elem()
	for i := 0; i < cp.Elem().NumField(); i++ {
		f := cp.Elem().Field(i)
		if !f.CanSet() {
			return nil, false
		}
		switch {
		case f.Kind() == reflect.String:
			f.SetString(r.scrub(f.String()))
		case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.String:
			s := reflect.MakeSlice(f.Type(), f.Len(), f.Len())
			for j := 0; j < f.Len(); j++ {
				s.Index(j).SetString(r.scrub(f.Index(j).String()))
			}
			f.Set(s)
		case f.Type() == errType && !f.IsNil():
			f.Set(reflect.ValueOf(r.scrubErr(f.Interface().(error))))
		}
	}
	c, ok := cp.Interface().(error)
	if !ok || r.scrub(c.Error()) != c.Error() {
		return nil, false
	}
	return c, true
}
