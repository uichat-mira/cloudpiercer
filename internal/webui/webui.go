// Package webui provides the small server-rendered Cloudpiercer interface.
// It owns presentation only; identity, authorization and device state remain
// with the calling service.
package webui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/devicerelease"
	"github.com/uichat-mira/cloudpiercer/internal/localaccount"
)

//go:embed assets/*
var assets embed.FS

const IconPath = "/brand/cloudpiercer/icon-v1.png"

// CSS and JS are shipped with the HTML that uses them. Content-derived URLs
// prevent an older cached stylesheet or script from rendering a newer page.
func assetVersion(content []byte) string {
	return fmt.Sprintf("v=%x", sha256.Sum256(content))
}

func versionedAsset(name string) string {
	content, err := assets.ReadFile("assets/" + name)
	if err != nil {
		panic(err)
	}
	return "/brand/cloudpiercer/" + name + "?" + assetVersion(content)
}

var page = template.Must(template.New("page.html").Funcs(template.FuncMap{"assetURL": versionedAsset}).ParseFS(assets, "assets/*.html"))

type Device struct {
	Name, SystemName, OS, Arch string
	ID, Pin, State             string
	Bound, Online              bool
}

type Authorization struct {
	ID, Client, Callback, Expires           string
	Kind, LastUsed, Status, AbsoluteExpires string
	Devices                                 []string
}
type Page struct {
	Local, Registration                                                       bool
	Users                                                                     []localaccount.User
	PairName, PairPlatform, RenameError, RenameValue, RenameID                string
	deviceLabels                                                              map[string]string
	Edition                                                                   *edition
	PATConfig, PATExpiry, OAuthConfig                                         string
	Account                                                                   string
	ServerRevision, ServerModified                                            string
	SignedIn                                                                  bool
	PATEnabled, DelegationEnabled, HasBoundDevice                             bool
	Authorizations                                                            []Authorization
	View, Section, Title, Message, Back, Endpoint, AuthOrigin, Origin         string
	Hosted, Managed, OwnerEnabled                                             bool
	OwnerNotice, OwnerSecret, OwnerAppID, OwnerOrigin                         string
	Code, Device, Fingerprint, Error                                          string
	Devices                                                                   []Device
	ConsentProof, ConsentFlow, ConsentClient, ConsentRedirect, ConsentSubject string
	AccountWide                                                               bool
	ConsentDevices                                                            []string
	OAuthReturnURL                                                            string
}

// Render keeps the no-script policy and same-origin form boundary.
func Render(w http.ResponseWriter, status int, data Page) {
	data.prepareLabels()
	var body bytes.Buffer
	if err := page.ExecuteTemplate(&body, "page.html", data); err != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	csp := "default-src 'none'; style-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	if data.View != "oauth-return" && data.View != "oauth-consent" {
		csp += "; script-src 'self'; manifest-src 'self'"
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
	if data.Local || data.SignedIn || data.View == "manage" || data.View == "owner-setup" || data.View == "owner-login" || data.View == "owner-app" || data.View == "oauth-consent" {
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

func Register(mux *http.ServeMux, public Page, session func(*http.Request) string) {
	registerPublic(mux, public, session, publishedDevices(), deviceMirror)
}

func registerPublic(mux *http.ServeMux, public Page, session func(*http.Request) string, c *devicerelease.Catalog, mirror string) {
	editions := registerDevices(mux, c, mirror, public)
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data := public
		if session != nil {
			data.Account = session(r)
			data.SignedIn = data.Account != ""
		}
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(params["channel"]) > 1 {
			http.NotFound(w, r)
			return
		}
		channel := params.Get("channel")
		if channel == "" {
			channel = "classic"
			if public.Local {
				channel = "native"
			}
		}
		data.Edition = editions[channel]
		if data.Edition == nil && (public.Local || channel != "classic") {
			http.NotFound(w, r)
			return
		}
		data.View, data.Title = "download", "下载客户端"
		Render(w, http.StatusOK, data)
	})

	publicPage := func(route, view, title string) {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			data := public
			if session != nil {
				data.Account = session(r)
				data.SignedIn = data.Account != ""
			}
			data.View, data.Title = view, title
			if view == "guide" {
				data.Edition = editions["native"]
			}
			Render(w, http.StatusOK, data)
		})
	}
	publicPage("/connect", "guide", "连接方法")
	publicPage("/self-host", "self-host", "私有化部署")
	publicPage("/api", "api", "API · 命令行")
	if public.Local {
		publicPage("/go", "go", "穿云 Go")
	} else {
		publicPage("/go", "go", "穿云 Go 与经典版对比")
	}

	for _, asset := range []struct{ path, file, contentType string }{
		{IconPath, "cloudpiercer-icon-512.png", "image/png"},
		{"/brand/cloudpiercer/icon-192.png", "cloudpiercer-icon-192.png", "image/png"},
		{"/brand/cloudpiercer/site.webmanifest", "site.webmanifest", "application/manifest+json"},
		{"/install.sh", "install.sh", "text/plain; charset=utf-8"},
		{"/install.ps1", "install.ps1", "text/plain; charset=utf-8"},
		{"/install.cjs", "install.cjs", "text/plain; charset=utf-8"},
		{"/brand/cloudpiercer/mira-organization.png", "mira-organization.png", "image/png"},
		{"/brand/cloudpiercer/icon-32.png", "cloudpiercer-icon-32.png", "image/png"},
		{"/brand/cloudpiercer/favicon.svg", "favicon.svg", "image/svg+xml"},
		{"/brand/cloudpiercer/favicon.ico", "favicon.ico", "image/x-icon"},
		{"/brand/cloudpiercer/apple-touch-icon.png", "apple-touch-icon.png", "image/png"},
		{"/brand/cloudpiercer/theme.css", "theme.css", "text/css; charset=utf-8"},
		{"/brand/cloudpiercer/copy.js", "copy.js", "text/javascript; charset=utf-8"},
	} {
		if public.Local && strings.HasPrefix(asset.path, "/install.") {
			continue
		}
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
			versioned := asset.file == "theme.css" || asset.file == "copy.js"
			matched := versioned && r.URL.RawQuery == assetVersion(content)
			if (r.URL.RawQuery != "" || r.URL.ForceQuery) && !matched {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", asset.contentType)
			if matched {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if versioned || asset.file == "site.webmanifest" || asset.path == "/install.sh" || asset.path == "/install.ps1" || asset.path == "/install.cjs" {
				w.Header().Set("Cache-Control", "no-cache")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(content)
			}
		})
	}
}
