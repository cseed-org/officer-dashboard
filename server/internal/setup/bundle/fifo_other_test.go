//go:build !unix

package bundle

import "errors"

func makeFIFO(string) error { return errors.New("FIFOs are a Unix feature") }
