package conformance

// sampleInventory returns a small valid inventory and a tree that has what it
// refers to: four units, one of each status but two implemented.
//
//declscope:shared // the tests of check, tally and document start from it
func sampleInventory() (*inventory, *tree) {
	inv := &inventory{
		files: []*rfcFile{{
			name: "rfc9000.yaml", RFC: 9000, Title: "Sample",
			Errata:   []erratum{{ID: 7, Status: "verified", Section: "2", Effect: "Reads otherwise."}},
			Sections: []section{{Section: "1", Review: reviewUnreviewed, Note: "Not read."}, {Section: "2", Review: reviewReviewed}},
			Requirements: []*requirement{
				{
					ID: "RFC9000-2-01", Section: "2", Level: "MUST", Text: "It MUST.", Errata: []int{7}, Corrected: "It MUST so.",
					When: condition{Security: []string{"unauthenticated"}, Settings: []string{"padding"}},
					Full: map[string]binding{
						"control-client": {Status: statusImplemented, Spec: []string{"5.1"}, Code: []string{"a/a.go#T"}, Tests: []string{"a.TestA"}},
						"server":         {Status: statusPartial, Spec: []string{"5.1"}, Code: []string{"a/a.go#T"}, Note: "Half | of it."},
					},
				},
				{
					ID: "RFC9000-2-02", Section: "2", Level: "MAY", Text: "It MAY.",
					Light: map[string]binding{
						"session-sender":    {Status: statusImplemented, Spec: []string{"5.1"}, Code: []string{"a/a.go#T"}},
						"session-reflector": {Status: statusNotApplicable, Note: "No."},
					},
				},
			},
		}},
		scope: scopeFile{Unreviewed: []unreviewedRFC{{RFC: 9001, Title: "Other", Note: "Not read."}}},
		evidence: evidenceFile{
			Settings: map[string]string{"padding": "With padding."},
			Records: []*record{{
				ID: "peer-run", Level: evidenceSoftware, Outcome: outcomePass, Date: "2026-01-02", Commit: "0123abc",
				Peer:      peer{Name: "Peer", Version: "1.0", Platform: "linux/amd64", Image: "peer:1", Digest: "sha256:00"},
				Direction: directionToPeer, Profile: profileFull, Families: []string{"ipv4"}, Security: []string{"unauthenticated"},
				Settings: []string{"padding"}, Tests: []string{"a.TestPeer"}, Links: []string{"https://example.com/run"},
				Observed: "It passed.", Verifies: []string{"RFC9000-2-01"},
			}},
		},
	}
	tr := &tree{
		root:     "testdata-does-not-exist",
		sections: map[string]bool{"5.1": true},
		tests:    map[string]*testFunc{"a.TestA": {plain: true}, "a.TestPeer": {skips: true}},
		symbols:  map[string]map[string]bool{"a/a.go": {"T": true}},
	}
	return inv, tr
}
