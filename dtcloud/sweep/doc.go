// Package sweep deletes what acceptance runs left behind in the test project.
//
// Sweepers find leftovers by acctest.ResourcePrefix and live together so that
// Dependencies can order deletes across services. Run `make sweep`; it refuses
// to start unless the key is on DTCLOUD_TEST_PROJECT_ID. Elastic IPs have no
// name and are only released on request (see elastic_ip_test.go).
package sweep
