package caldav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
)

// Share is one person a calendar is shared with.
type Share struct {
	Email    string
	Access   string // "read" or "read-write"
	Accepted bool
}

// sharingAnswer is what one PROPFIND says about a calendar: whether it belongs
// to someone else (shared-owner) and whom it is shared with (invite).
type sharingAnswer struct {
	Foreign bool
	Shares  []Share
}

// calendarSharing reads the sharing properties of one calendar. iCloud exposes
// them under the calendarserver namespace; a server that does not answer still
// leaves the calendar usable, so an error here is not fatal.
func (c *Client) calendarSharing(ctx context.Context, calendarURL string) (sharingAnswer, error) {
	body := `<?xml version="1.0"?>
<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <d:prop><d:resourcetype/><cs:shared-owner/><cs:invite/></d:prop>
</d:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", calendarURL, bytes.NewReader([]byte(body)))
	if err != nil {
		return sharingAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "0")
	req.SetBasicAuth(c.config.Username, c.config.Password)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return sharingAnswer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 207 {
		return sharingAnswer{}, fmt.Errorf("PROPFIND returned %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return sharingAnswer{}, err
	}
	return parseSharing(buf.Bytes()), nil
}

type shareXML struct {
	Responses []struct {
		Propstat []struct {
			Prop struct {
				Resourcetype struct {
					SharedOwner *struct{} `xml:"shared-owner"`
				} `xml:"resourcetype"`
				SharedOwner string `xml:"shared-owner"`
				Invite      struct {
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
			for _, u := range ps.Prop.Invite.Users {
				share := Share{Email: trimMailto(u.Href), Accepted: u.Accepted != nil}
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
