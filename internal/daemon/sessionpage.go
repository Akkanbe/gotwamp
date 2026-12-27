package daemon

import (
	"strings"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/schedule"
)

const (
	// maxPageSessions caps the sessions of one ListSessions response. A
	// session with the longest name, target and label values and a full last
	// result takes about 6.9 KB, so that a page of them stays below
	// maxPageOctets, and up to 8.5 KB with the most thresholds, so that a page
	// ends earlier; a usual one takes about 720 octets.
	maxPageSessions = 400
	// sessionFraming is the most that the field tag and the length of a
	// session add to its size in the response.
	sessionFraming = 6
	// pageFraming is the most that the other fields take, the longest token
	// being that of a name of 63 octets.
	pageFraming = 128
)

// sessionPage builds the ListSessions response to req from all the sessions,
// sorted by name. view gives the entry of a session; it is called for those of
// the page only.
//
//declscope:shared // ListSessions answers with it
func sessionPage(req *gotwampv1.ListSessionsRequest, sessions []schedule.Status, view func(schedule.Status) *gotwampv1.Session) (*gotwampv1.ListSessionsResponse, error) {
	resp := &gotwampv1.ListSessionsResponse{SessionsTotal: count32(len(sessions))}
	if token := req.GetPageToken(); token != "" {
		fields, err := decodePageToken(token)
		if err != nil || len(fields) != 2 || fields[0] != "session" || !config.ValidName(fields[1]) {
			return nil, errPageToken()
		}
		sessions = pageAfter(sessions, fields[1], func(s schedule.Status, name string) int {
			return strings.Compare(s.Spec.Name, name)
		})
	}
	limit := pageLimit(req.GetLimit(), maxPageSessions)
	octets := pageFraming
	for i, s := range sessions {
		if i < limit {
			v := view(s)
			// Label names, the zone of a target and error messages have no
			// limit of their own, so the size counts too.
			octets += proto.Size(v) + sessionFraming
			if i == 0 || octets <= maxPageOctets {
				resp.Sessions = append(resp.Sessions, v)
				continue
			}
		}
		resp.NextPageToken = encodePageToken("session", sessions[i-1].Spec.Name)
		break
	}
	return resp, nil
}
