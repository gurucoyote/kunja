package caldav

import (
	"strings"
	"testing"
)

func TestParseSharing_PrivateCalendarHasNoShares(t *testing.T) {
	raw := `<?xml version="1.0"?>
<multistatus xmlns="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <response><propstat>
    <prop><resourcetype><collection/><calendar/></resourcetype></prop>
    <status>HTTP/1.1 200 OK</status>
  </propstat></response>
</multistatus>`
	got := parseSharing([]byte(raw))
	if got.Foreign || len(got.Shares) != 0 {
		t.Fatalf("private must have no shares: %+v", got)
	}
}

func TestParseSharing_ReadsInvitesAndOwnership(t *testing.T) {
	raw := `<?xml version="1.0"?>
<multistatus xmlns="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <response><propstat>
    <prop>
      <resourcetype><collection/><calendar/><cs:shared-owner/></resourcetype>
      <cs:invite><user>
        <href>mailto:pe@example.org</href>
        <invite-accepted/>
        <access><read-write/></access>
      </user><user>
        <href>mailto:other@example.org</href>
        <invite-noresponse/>
        <access><read/></access>
      </user></cs:invite>
    </prop>
    <status>HTTP/1.1 200 OK</status>
  </propstat></response>
</multistatus>`
	got := parseSharing([]byte(raw))
	if !got.Foreign {
		t.Error("shared-owner muss als fremd gelten")
	}
	if len(got.Shares) != 2 {
		t.Fatalf("zwei Freigaben erwartet: %+v", got.Shares)
	}
	if s := got.Shares[0]; !strings.Contains(s.Email, "pe@example.org") || s.Access != "read-write" || !s.Accepted {
		t.Errorf("erste Freigabe falsch: %+v", s)
	}
	if s := got.Shares[1]; s.Access != "read" || s.Accepted {
		t.Errorf("zweite Freigabe falsch: %+v", s)
	}
}

func TestParseSharing_BrokenXMLIsEmptyNotAPanic(t *testing.T) {
	if got := parseSharing([]byte("kein xml")); got.Foreign || len(got.Shares) != 0 {
		t.Fatalf("kaputtes XML: %+v", got)
	}
}
