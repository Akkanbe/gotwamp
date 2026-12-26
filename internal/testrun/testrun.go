// Package testrun carries out TWAMP test runs described by the API's
// TestSpec, in the process that asks for them: gotwampd for its monitoring
// sessions and RunTest, and gotwamp for "ping --direct" (ADR 0019).
//
// It goes from the request to the results: Overlay applies a TestSpec to
// the sender defaults, NewPlan resolves the outcome into what the sender and
// the control client take, a Runner carries out a Plan, and an AdHoc does all
// of it for one ad hoc test, whose run it turns into the events of RunTest.
// What surrounds a run (the schedule, the result store and the exporters,
// the limits, the RPCs) belongs to its callers.
package testrun
