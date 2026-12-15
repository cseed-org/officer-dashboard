package store_test

import (
	"officerdashboard/internal/store"
	"officerdashboard/internal/store/storetest"
)

func init() { store.OpenReady = storetest.Open }
