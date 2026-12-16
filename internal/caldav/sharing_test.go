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

func TestParseSharing_ReadsOwnerAndShareNames(t *testing.T) {
	raw := `<?xml version="1.0"?>
<multistatus xmlns="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <response><propstat>
    <prop>
      <owner><href>/other/principal/</href></owner>
      <resourcetype><collection/><calendar/></resourcetype>
      <cs:invite><user>
        <href>mailto:alice@example.org</href>
        <common-name>Alice Example</common-name>
        <invite-accepted/>
        <access><read-write/></access>
      </user></cs:invite>
    </prop>
    <status>HTTP/1.1 200 OK</status>
  </propstat></response>
</multistatus>`
	got := parseSharing([]byte(raw))
	if got.Owner != "/other/principal/" {
		t.Errorf("owner = %q, want /other/principal/", got.Owner)
	}
	if len(got.Shares) != 1 || got.Shares[0].Name != "Alice Example" || got.Shares[0].Email != "alice@example.org" {
		t.Fatalf("shares with names = %+v", got.Shares)
	}
}

func TestOwnerIsForeign(t *testing.T) {
	cases := []struct {
		name        string
		owner       string
		principal   string
		wantForeign bool
		wantKnown   bool
	}{
		{"same", "/123/principal/", "/123/principal/", false, true},
		{"same without slash", "/123/principal", "/123/principal/", false, true},
		{"other account", "/456/principal/", "/123/principal/", true, true},
		{"empty", "", "/123/principal/", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			foreign, known := ownerIsForeign(tc.owner, tc.principal)
			if foreign != tc.wantForeign || known != tc.wantKnown {
				t.Fatalf("ownerIsForeign(%q, %q) = (%v, %v), want (%v, %v)",
					tc.owner, tc.principal, foreign, known, tc.wantForeign, tc.wantKnown)
			}
		})
	}
}

func TestParsePrincipalInfo(t *testing.T) {
	raw := `<?xml version="1.0"?>
<multistatus xmlns="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <response><propstat><prop>
    <displayname>Martin Example</displayname>
    <calendar-user-address-set>
      <href>mailto:me@example.org</href>
      <href>mailto:Other@Example.org</href>
    </calendar-user-address-set>
  </prop></propstat></response>
</multistatus>`
	got := parsePrincipalInfo([]byte(raw))
	if got.Name != "Martin Example" {
		t.Errorf("principal name = %q", got.Name)
	}
	if len(got.Addresses) != 2 || got.Addresses[0] != "me@example.org" || got.Addresses[1] != "other@example.org" {
		t.Fatalf("principal addresses = %+v", got.Addresses)
	}
}

func TestResolveSharing(t *testing.T) {
	own := principalInfo{Name: "Owner Example", Addresses: []string{"owner@example.org"}}
	other := principalInfo{Name: "Other Example", Addresses: []string{"other@example.org"}}
	shares := []Share{
		{Email: "owner@example.org"},
		{Email: "other@example.org", Name: "Other Example"},
		{Email: "alice@example.org", Name: "Alice Example", Accepted: true},
	}
	t.Run("own calendar", func(t *testing.T) {
		foreign, ownerName, got := resolveSharing(sharingAnswer{Owner: "/123/principal/", Shares: shares}, "/123/principal/", own, own)
		if foreign || ownerName != "Owner Example" {
			t.Fatalf("foreign=%v owner=%q", foreign, ownerName)
		}
		if len(got) != 2 || got[0].Email != "other@example.org" || got[1].Email != "alice@example.org" || !got[1].Accepted {
			t.Fatalf("shares = %+v", got)
		}
	})
	t.Run("foreign calendar", func(t *testing.T) {
		foreign, ownerName, got := resolveSharing(sharingAnswer{Owner: "/456/principal/", Shares: shares}, "/123/principal/", own, other)
		if !foreign || ownerName != "Other Example" {
			t.Fatalf("foreign=%v owner=%q", foreign, ownerName)
		}
		if len(got) != 1 || got[0].Email != "alice@example.org" {
			t.Fatalf("shares = %+v", got)
		}
	})
	t.Run("foreign without owner href uses marker", func(t *testing.T) {
		foreign, ownerName, got := resolveSharing(sharingAnswer{Foreign: true, Shares: shares}, "/123/principal/", own, own)
		if !foreign || ownerName != "" {
			t.Fatalf("foreign=%v owner=%q", foreign, ownerName)
		}
		if len(got) != 2 || got[0].Email != "other@example.org" || got[1].Email != "alice@example.org" {
			t.Fatalf("shares = %+v", got)
		}
	})
}

func TestFilterShares(t *testing.T) {
	shares := []Share{
		{Email: "Me@Example.org", Access: "read-write", Accepted: true},
		{Email: "owner@example.org", Access: "read-write", Accepted: true},
		{Email: "other@example.org", Name: "Other Person", Access: "read", Accepted: false},
	}
	got := filterShares(shares, "mailto:me@example.org", "owner@example.org")
	if len(got) != 1 {
		t.Fatalf("filtered shares = %+v, want one", got)
	}
	if got[0].Email != "other@example.org" || got[0].Name != "Other Person" || got[0].Access != "read" || got[0].Accepted {
		t.Fatalf("remaining share = %+v", got[0])
	}
}

func TestParseSharing_BrokenXMLIsEmptyNotAPanic(t *testing.T) {
	if got := parseSharing([]byte("kein xml")); got.Foreign || len(got.Shares) != 0 {
		t.Fatalf("kaputtes XML: %+v", got)
	}
}
