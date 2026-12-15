package store

// OpenReady is storetest.Open, set by ready_link_test.go: these tests are in package store
// and cannot import a package that imports it. Tests of the migrations, of an upgrade or of
// the first start call Open on an empty file instead.
var OpenReady func(path string) (*DB, error)
