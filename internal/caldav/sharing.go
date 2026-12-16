package caldav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
)

// Share is one person a calendar is shared with.
type Share struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Access   string `json:"access"` // "read" or "read-write"
	Accepted bool   `json:"accepted"`
}

// sharingAnswer is what one PROPFIND says about a calendar: who owns it
// (DAV:owner), whether it belongs to another account, and whom it is shared
// with (invite).
type sharingAnswer struct {
	Owner   string
	Foreign bool
	Shares  []Share
}

// ownerIsForeign compares a DAV:owner href with the current principal path.
// The bool reports whether the owner was known at all.
func ownerIsForeign(ownerHref, principalPath string) (bool, bool) {
	owner := normalizePath(ownerHref)
	principal := normalizePath(principalPath)
	if owner == "" || principal == "" {
		return false, false
	}
	return !strings.EqualFold(owner, principal), true
}

func normalizePath(path string) string {
	return strings.TrimRight(strings.TrimSpace(path), "/")
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(trimMailto(strings.TrimSpace(email))))
}

// filterShares removes shares whose email matches one of the excluded
// addresses (case-insensitive, ignoring a mailto: prefix).
func filterShares(shares []Share, exclude ...string) []Share {
	excluded := make(map[string]bool, len(exclude))
	for _, email := range exclude {
		if normalized := normalizeEmail(email); normalized != "" {
			excluded[normalized] = true
		}
	}
	var out []Share
	for _, share := range shares {
		if excluded[normalizeEmail(share.Email)] {
			continue
		}
		out = append(out, share)
	}
	return out
}

type principalInfo struct {
	Name      string
	Addresses []string
}

func parsePrincipalInfo(raw []byte) principalInfo {
	var doc struct {
		Responses []struct {
			Propstat []struct {
				Prop struct {
					DisplayName string `xml:"displayname"`
					Addresses   struct {
						Hrefs []string `xml:"href"`
					} `xml:"calendar-user-address-set"`
				} `xml:"prop"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return principalInfo{}
	}
	var out principalInfo
	seen := map[string]bool{}
	for _, r := range doc.Responses {
		for _, ps := range r.Propstat {
			if name := strings.TrimSpace(ps.Prop.DisplayName); name != "" && out.Name == "" {
				out.Name = name
			}
			for _, href := range ps.Prop.Addresses.Hrefs {
				email := normalizeEmail(href)
				if email == "" || seen[email] {
					continue
				}
				seen[email] = true
				out.Addresses = append(out.Addresses, email)
			}
		}
	}
	return out
}

// resolveSharing derives ownership and visible shares for one calendar from
// its PROPFIND answer and the current/owner principal information.
func resolveSharing(answer sharingAnswer, principalPath string, own, owner principalInfo) (bool, string, []Share) {
	foreign := answer.Foreign
	ownerName := ""
	ownerAddresses := owner.Addresses
	if f, known := ownerIsForeign(answer.Owner, principalPath); known {
		foreign = f
		if foreign {
			ownerName = owner.Name
		} else {
			ownerName = own.Name
			ownerAddresses = own.Addresses
		}
	} else if !foreign {
		ownerName = own.Name
		ownerAddresses = own.Addresses
	}
	exclude := make([]string, 0, len(own.Addresses)+len(ownerAddresses))
	exclude = append(exclude, own.Addresses...)
	exclude = append(exclude, ownerAddresses...)
	return foreign, ownerName, filterShares(answer.Shares, exclude...)
}

func (c *Client) principalInfo(ctx context.Context, principalPath string) principalInfo {
	target, err := c.ensureURL(principalPath)
	if err != nil {
		return principalInfo{}
	}
	body := `<?xml version="1.0"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop><d:displayname/><c:calendar-user-address-set/></d:prop>
</d:propfind>`
	raw, err := c.propfind(ctx, target, body)
	if err != nil {
		return principalInfo{}
	}
	return parsePrincipalInfo(raw)
}

// calendarSharing reads the sharing properties of one calendar. iCloud exposes
// them under the calendarserver namespace; a server that does not answer still
// leaves the calendar usable, so an error here is not fatal.
func (c *Client) calendarSharing(ctx context.Context, calendarURL string) (sharingAnswer, error) {
	body := `<?xml version="1.0"?>
<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <d:prop><d:resourcetype/><d:owner/><cs:shared-owner/><cs:invite/></d:prop>
</d:propfind>`
	raw, err := c.propfind(ctx, calendarURL, body)
	if err != nil {
		return sharingAnswer{}, err
	}
	return parseSharing(raw), nil
}

func (c *Client) propfind(ctx context.Context, targetURL, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", targetURL, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "0")
	req.SetBasicAuth(c.config.Username, c.config.Password)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 207 {
		return nil, fmt.Errorf("PROPFIND returned %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type shareXML struct {
	Responses []struct {
		Propstat []struct {
			Prop struct {
				Resourcetype struct {
					SharedOwner *struct{} `xml:"shared-owner"`
				} `xml:"resourcetype"`
				SharedOwner string `xml:"shared-owner"`
				Owner       struct {
					Href string `xml:"href"`
				} `xml:"owner"`
				Invite struct {
					Users []struct {
						Href       string `xml:"href"`
						CommonName string `xml:"common-name"`
						Access     struct {
							ReadWrite *struct{} `xml:"read-write"`
						} `xml:"access"`
						Accepted   *struct{} `xml:"invite-accepted"`
						NoResponse *struct{} `xml:"invite-noresponse"`
					} `xml:"user"`
				} `xml:"invite"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// parseSharing reads ownership and shares from a PROPFIND answer.
func parseSharing(raw []byte) sharingAnswer {
	var doc shareXML
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return sharingAnswer{}
	}
	var out sharingAnswer
	for _, r := range doc.Responses {
		for _, ps := range r.Propstat {
			if ps.Prop.Resourcetype.SharedOwner != nil || ps.Prop.SharedOwner != "" {
				out.Foreign = true
			}
			if href := strings.TrimSpace(ps.Prop.Owner.Href); href != "" && out.Owner == "" {
				out.Owner = href
			}
			for _, u := range ps.Prop.Invite.Users {
				share := Share{
					Email:    trimMailto(strings.TrimSpace(u.Href)),
					Name:     strings.TrimSpace(u.CommonName),
					Accepted: u.Accepted != nil,
				}
				share.Access = "read"
				if u.Access.ReadWrite != nil {
					share.Access = "read-write"
				}
				out.Shares = append(out.Shares, share)
			}
		}
	}
	return out
}

func trimMailto(href string) string {
	const prefix = "mailto:"
	if len(href) > len(prefix) && href[:len(prefix)] == prefix {
		return href[len(prefix):]
	}
	return href
}
