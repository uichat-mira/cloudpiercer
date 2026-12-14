// Package webui provides the small server-rendered Cloudpiercer interface.
// It owns presentation only; identity, authorization and device state remain
// with the calling service.
package webui

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed assets/*
var assets embed.FS

const IconPath = "/brand/cloudpiercer/icon-v1.png"

var page = template.Must(template.ParseFS(assets, "assets/page.html"))

type Device struct {
	ID, Pin, State string
	Bound, Online  bool
}

type Authorization struct {
	ID, Client, Callback, Expires           string
	Kind, LastUsed, Status, AbsoluteExpires string
	Devices                                 []string
}
type Page struct {
	PATConfig, PATExpiry, OAuthConfig                                         string
	Account                                                                   string
	PATEnabled, DelegationEnabled, HasBoundDevice                             bool
	Authorizations                                                            []Authorization
	View, Section, Title, Message, Back, Endpoint, AuthOrigin                 string
	Hosted, Managed, OwnerEnabled                                             bool
	OwnerNotice, OwnerSecret, OwnerAppID, OwnerOrigin                         string
	Code, Device, Fingerprint, Error                                          string
	Devices                                                                   []Device
	ConsentProof, ConsentFlow, ConsentClient, ConsentRedirect, ConsentSubject string
	ConsentDevices                                                            []string
	OAuthReturnURL                                                            string
}

// Render keeps the no-script policy and same-origin form boundary.
func Render(w http.ResponseWriter, status int, data Page) {
	var body bytes.Buffer
	if err := page.ExecuteTemplate(&body, "page.html", data); err != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	csp := "default-src 'none'; style-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	if data.View == "manage" || data.View == "pat-result" {
		csp += "; script-src 'self'"
	}
	if data.View == "oauth-return" {
		// Commit a new document before navigating to the registered callback.
		// Chromium otherwise applies the consent form's CSP to every hop of
		// the external client's redirect chain. This document has no forms.
		csp = "default-src 'none'; style-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
		w.Header().Set("Refresh", "0; url="+data.OAuthReturnURL)
	}
	w.Header().Set("Content-Security-Policy", csp)
	// Retain the exact Origin on native same-origin form submissions.
	w.Header().Set("Referrer-Policy", "no-referrer")
	if data.View == "manage" || data.View == "owner-setup" || data.View == "owner-login" || data.View == "owner-app" || data.View == "oauth-consent" {
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

func Register(mux *http.ServeMux) {
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		Render(w, http.StatusOK, Page{View: "download", Title: "下载客户端"})
	})

	for _, asset := range []struct{ path, file, contentType string }{
		{IconPath, "cloudpiercer-icon-512.png", "image/png"},
		{"/brand/cloudpiercer/icon-32.png", "cloudpiercer-icon-32.png", "image/png"},
		{"/brand/cloudpiercer/theme.css", "theme.css", "text/css; charset=utf-8"},
		{"/brand/cloudpiercer/copy.js", "copy.js", "text/javascript; charset=utf-8"},
	} {
		content, err := assets.ReadFile("assets/" + asset.file)
		if err != nil {
			panic(err)
		}
		mux.HandleFunc(asset.path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if r.URL.RawQuery != "" || r.URL.ForceQuery {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(content)
			}
		})
	}
}
