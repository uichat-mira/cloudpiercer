package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"text/template"

	"github.com/uichat-mira/cloudpiercer/internal/devicerelease"
)

// Activate only a catalog checked against published assets. Empty until release.
const deviceMirror = ""

type edition struct {
	Channel, Tag, Revision, Command, Server string
	Downloads                               []devicerelease.Download
}

func (e edition) HasAndroid() bool {
	for _, download := range e.Downloads {
		if download.Platform == "android" {
			return true
		}
	}
	return false
}

func publishedDevices() *devicerelease.Catalog {
	raw, err := assets.ReadFile("assets/channels.json")
	if err != nil {
		panic(err)
	}
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	c, err := devicerelease.Parse(raw)
	if err != nil {
		panic(err)
	}
	return c
}

func registerDevices(mux *http.ServeMux, c *devicerelease.Catalog, mirror string, public Page) map[string]*edition {
	if c == nil {
		return nil
	}
	mux.HandleFunc("GET /device/channels.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(c)
		}
	})
	editions := make(map[string]*edition)
	for _, channel := range []string{"classic", "native"} {
		if public.Local && channel == "classic" {
			continue
		}
		e := edition{Channel: channel, Tag: c.Tag, Revision: c.Revision, Command: "device-setup"}
		if channel == "native" {
			e.Command = "login"
			if public.Local {
				e.Server = public.Origin
			}
		}
		for _, a := range c.Archives {
			if a.Channel != channel {
				continue
			}
			d, err := c.Resolve(c.Tag, channel, a.Platform, a.Arch, mirror)
			if err != nil {
				panic(err)
			}
			e.Downloads = append(e.Downloads, d)
		}
		editions[channel] = &e
		for _, ext := range []string{"sh", "ps1"} {
			file := "channel." + ext
			t := template.Must(template.ParseFS(assets, "assets/"+file))
			var script bytes.Buffer
			if err := t.Execute(&script, e); err != nil {
				panic(err)
			}
			handler := func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RawQuery != "" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
				if r.Method == http.MethodGet {
					w.Write(script.Bytes())
				}
			}
			mux.HandleFunc("GET /device/"+channel+"/install."+ext, handler)
			if public.Local {
				mux.HandleFunc("GET /install."+ext, handler)
			}
			if public.Local || channel == "classic" {
				mux.HandleFunc("GET /device/install."+ext, handler)
			}
		}
	}
	return editions
}
