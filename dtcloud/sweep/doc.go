// Package sweep deletes what acceptance runs left behind in the test project.
//
// A test that fails halfway, or a run that is cancelled, can leave real
// resources behind. The sweepers find them by name and delete them. They live
// together in this package's test binary, rather than beside each service, so
// that Dependencies can order deletes across services: a network cannot be
// deleted while a router interface still sits on it. All of it is test code,
// so none of it is linked into the provider.
//
// Run it with `make sweep`. It only touches resources named with
// acctest.ResourcePrefix, and it refuses to start unless the API key is pointed
// at DTCLOUD_TEST_PROJECT_ID. Elastic IPs have no name to go by; they are only
// released on request, see elastic_ip_test.go.
package sweep
