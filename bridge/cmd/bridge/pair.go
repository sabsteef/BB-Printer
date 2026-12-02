package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// accessToken is the Cloudflare Access service token as stored next to the compose file (cf-access.json).
type accessToken struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

const maxAccessFile = 4 << 10

// pairingCode builds the code the app pastes on first run: base64 of {"url","token","cf_id","cf_secret"}.
// access may be nil when the app reaches the bridge directly (LAN or VPN) without Cloudflare Access.
func pairingCode(rawURL, token string, access io.Reader) (string, error) {
	if access == nil {
		return encodePairing(rawURL, token, nil)
	}
	data, err := io.ReadAll(io.LimitReader(access, maxAccessFile+1))
	if err != nil {
		return "", fmt.Errorf("pair: read access token: %w", err)
	}
	if len(data) > maxAccessFile {
		return "", errors.New("pair: access token file is too large")
	}
	var at accessToken
	if err := json.Unmarshal(data, &at); err != nil {
		return "", errors.New("pair: access token must be JSON {\"client_id\",\"client_secret\"}")
	}
	return encodePairing(rawURL, token, &at)
}

func encodePairing(rawURL, token string, at *accessToken) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("pair: give the bridge address as https://host (or http://<lan-ip>:8080 at home)")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("pair: the address must not contain credentials, a query or a fragment")
	}
	payload := map[string]string{"url": strings.TrimRight(u.String(), "/"), "token": token}
	if at != nil {
		id, secret := strings.TrimSpace(at.ClientID), strings.TrimSpace(at.ClientSecret)
		if id == "" || secret == "" {
			return "", errors.New("pair: access token needs both client_id and client_secret")
		}
		payload["cf_id"], payload["cf_secret"] = id, secret
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("pair: encode: %w", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}
