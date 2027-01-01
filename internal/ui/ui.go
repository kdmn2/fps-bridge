// Package ui serves the small local web page used to pick collections and run a sync.
package ui

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/syncer"
)

//go:embed index.html
var indexHTML []byte

// Server is the web page, a thin layer over the shared controller.
type Server struct {
	Ctl *ctl.Controller
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/state", s.getState)
	mux.HandleFunc("GET /api/collections", s.getCollections)
	mux.HandleFunc("POST /api/config", s.postConfig)
	mux.HandleFunc("POST /api/sync", s.postSync)
	mux.HandleFunc("POST /api/cancel", s.postCancel)
	mux.HandleFunc("POST /api/answer", s.postAnswer)
	mux.HandleFunc("POST /api/game", s.postGame)
	mux.HandleFunc("POST /api/quake/scan", s.postQuakeScan)
	mux.HandleFunc("GET /api/library", s.getLibrary)
	mux.HandleFunc("POST /api/library/sync", s.postLibrarySync)
	mux.HandleFunc("GET /api/play", s.getPlay)
	mux.HandleFunc("POST /api/play", s.postPlay)
	mux.HandleFunc("GET /api/play/port", s.getPlayPort)
	mux.HandleFunc("POST /api/play/port", s.postPlayPort)
	mux.HandleFunc("POST /api/scan", s.postScan)
	mux.HandleFunc("GET /api/saves/conflicts", s.getConflicts)
	mux.HandleFunc("POST /api/saves/settle", s.postSettle)
	return guard(mux)
}

// guard blocks DNS-rebinding and cross-site requests: this server drives file writes.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "[::1]" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					http.Error(w, "forbidden origin", http.StatusForbidden)
					return
				}
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	cfg := s.Ctl.Config()
	writeJSON(w, 200, map[string]any{
		"config": map[string]any{
			"server_url":      cfg.ServerURL,
			"token_set":       cfg.Token != "",
			"saves_token_set": cfg.SavesToken != "",
			"device_id":       cfg.DeviceID,
			"engine":          cfg.Engine,
			"default_iwad":    cfg.DefaultIWAD,
			"library_dir":     cfg.LibraryDir,
			"iwad_dir":        cfg.IWADDir,
			"auto_sync_saves": cfg.AutoSyncSaves,
			"verify_files":    cfg.VerifyFiles,
			"device_saves":    cfg.SaveSpace == "device",
			"quake_basedir":   cfg.Quake.BaseDir,
			"quake_port":      cfg.Quake.Port,
			"quake_args":      cfg.Quake.Args,
		},
		"game":  config.ParseGame(cfg.Game),
		"games": s.games(cfg),
		"quake": map[string]any{
			"basedirs": s.Ctl.QuakeBaseDirs(),
			"ports":    quakePorts(cfg),
		},
		"selected":     s.Ctl.Selected(),
		"selected_all": s.Ctl.SelectedAll(),
		"job":          s.Ctl.Job(),
	})
}

// games describes every game for the page: its settings and what was found on this device.
func (s *Server) games(cfg config.Config) []map[string]any {
	var out []map[string]any
	for _, g := range config.AllGames {
		gs := cfg.For(g)
		ports := []map[string]any{}
		src := gs.Ports
		if g == config.GameDoom {
			src = nil
			for _, p := range cfg.Ports {
				ports = append(ports, map[string]any{"label": p.Name, "problem": ""})
			}
		}
		for _, p := range src {
			ports = append(ports, map[string]any{"label": p.Label(), "problem": p.Problem()})
		}
		m := map[string]any{
			"id": g, "title": config.GameTitle(g), "shown": cfg.Shown(g),
			"basedir": gs.BaseDir, "port": gs.Port, "args": gs.Args, "ports": ports,
		}
		switch g {
		case config.GameQuake, config.GameQuake2, config.GameHalfLife:
			m["basedirs"] = s.Ctl.GameBaseDirs(g)
		case config.GameBuild:
			var data []map[string]any
			found := s.Ctl.BuildDataDirs()
			for _, bg := range build.Games {
				f := ""
				if d := found[bg.Slug]; len(d) > 0 {
					f = d[0]
				}
				data = append(data, map[string]any{"slug": bg.Slug, "title": bg.Title, "file": bg.File,
					"dir": gs.DataDirs[bg.Slug], "found": f, "ports": bg.Ports})
			}
			m["data"] = data
		}
		out = append(out, m)
	}
	return out
}

func (s *Server) getLibrary(w http.ResponseWriter, r *http.Request) {
	lib, err := s.Ctl.Library(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	type missing struct {
		Game  string `json:"game"`
		Title string `json:"title"`
		Count int    `json:"count"`
	}
	type pkg struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Game       string `json:"game"`
		Downloaded bool   `json:"downloaded,omitempty"`
	}
	type item struct {
		ID          string         `json:"id"`
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Count       int            `json:"count"`
		Games       map[string]int `json:"games"`
		Missing     []missing      `json:"missing,omitempty"` // base games this device lacks
		Packages    []pkg          `json:"packages"`          // to choose one by one
		Other       bool           `json:"other,omitempty"`   // the packages in no collection
	}
	out := make([]item, 0, len(lib))
	for _, c := range lib {
		it := item{c.CollectionID, c.Name, c.Description, len(c.PackageIDs), c.Games, nil, []pkg{}, c.Other}
		for _, p := range c.Items {
			it.Packages = append(it.Packages, pkg{p.ID, p.Title, p.Game, p.Downloaded})
		}
		for _, m := range c.Missing {
			it.Missing = append(it.Missing, missing{m.Game, m.Title, m.Count})
		}
		out = append(out, it)
	}
	writeJSON(w, 200, out)
}

func (s *Server) postLibrarySync(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Selected    []string `json:"selected"`
		Only        string   `json:"only"`
		DeleteFiles bool     `json:"delete_files"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if in.Only != "" && config.ParseGame(in.Only) != in.Only {
		fail(w, 400, errors.New("unknown game"))
		return
	}
	lib, err := s.Ctl.Library(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	if err := s.Ctl.StartLibrary(in.Selected, lib, in.Only, in.DeleteFiles); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"started": true})
}

func (s *Server) getPlay(w http.ResponseWriter, r *http.Request) {
	items := s.Ctl.PlayItems()
	if items == nil {
		items = []ctl.PlayItem{}
	}
	type item struct {
		Game    string `json:"game"`
		ID      string `json:"id"`
		Title   string `json:"title"`
		Sub     string `json:"sub"`
		Ready   bool   `json:"ready"`
		Problem string `json:"problem,omitempty"`
		Port    string `json:"port,omitempty"`
		Choice  bool   `json:"choice,omitempty"`
		Note    string `json:"note,omitempty"`
	}
	out := make([]item, 0, len(items))
	for _, p := range items {
		out = append(out, item{p.Game, p.ID, p.Title, p.Sub, p.Ready, p.Problem, p.Port, p.Choice, p.Note})
	}
	writeJSON(w, 200, out)
}

func (s *Server) postPlay(w http.ResponseWriter, r *http.Request) {
	var in struct{ Game, ID string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if s.Ctl.Job().Running {
		fail(w, http.StatusConflict, errors.New("a sync is running"))
		return
	}
	if err := s.Ctl.StartPlay(in.Game, in.ID); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"started": true})
}

// getPlayPort lists the ports a Play entry can start with.
func (s *Server) getPlayPort(w http.ResponseWriter, r *http.Request) {
	ch, err := s.Ctl.PortChoice(config.ParseGame(r.URL.Query().Get("game")), r.URL.Query().Get("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	type port struct {
		Label string `json:"label"`
		Note  string `json:"note,omitempty"`
		Off   bool   `json:"off,omitempty"`
	}
	ports := []port{}
	for _, p := range ch.Ports {
		ports = append(ports, port{p.Label, p.Note, p.Off})
	}
	writeJSON(w, 200, map[string]any{"auto": ch.Auto, "why": ch.Why, "chosen": ch.Chosen, "ports": ports})
}

func (s *Server) postPlayPort(w http.ResponseWriter, r *http.Request) {
	var in struct{ Game, ID, Port string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.Ctl.ChoosePort(config.ParseGame(in.Game), in.ID, in.Port); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) postScan(w http.ResponseWriter, r *http.Request) {
	var in struct{ Game string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	var added []string
	var err error
	switch in.Game {
	case config.GameDoom:
		added, err = s.Ctl.ScanPorts()
	case config.GameBuild:
		added, err = s.Ctl.ScanBuildPorts()
	default:
		added, err = s.Ctl.ScanGamePorts(in.Game)
	}
	if err != nil {
		fail(w, 500, err)
		return
	}
	if added == nil {
		added = []string{}
	}
	writeJSON(w, 200, map[string]any{"added": added})
}

func (s *Server) getCollections(w http.ResponseWriter, r *http.Request) {
	cols, err := s.Ctl.Collections(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	type item struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Count       int    `json:"count"`
	}
	out := make([]item, 0, len(cols))
	for _, col := range cols {
		out = append(out, item{col.CollectionID, col.Name, col.Description, len(col.PackageIDs)})
	}
	writeJSON(w, 200, out)
}

func (s *Server) postConfig(w http.ResponseWriter, r *http.Request) {
	var raw map[string]*string
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&raw); err != nil {
		fail(w, 400, err)
		return
	}
	err := s.Ctl.Update(func(c *config.Config) {
		set := func(key string, dst *string) {
			if v := raw[key]; v != nil {
				*dst = strings.TrimSpace(*v)
			}
		}
		set("server_url", &c.ServerURL)
		if v := raw["token"]; v != nil && strings.TrimSpace(*v) != "" { // empty keeps the saved token
			c.Token = strings.TrimSpace(*v)
		}
		set("engine", &c.Engine)
		set("default_iwad", &c.DefaultIWAD)
		set("library_dir", &c.LibraryDir)
		set("quake_basedir", &c.Quake.BaseDir)
		set("quake_port", &c.Quake.Port)
		set("quake_args", &c.Quake.Args)
		set("device_id", &c.DeviceID)
		set("iwad_dir", &c.IWADDir)
		if v := raw["saves_token"]; v != nil && strings.TrimSpace(*v) != "" {
			c.SavesToken = strings.TrimSpace(*v)
		}
		if v := raw["auto_sync_saves"]; v != nil {
			c.AutoSyncSaves = *v == "true"
		}
		if v := raw["verify_files"]; v != nil {
			c.VerifyFiles = *v == "true"
		}
		if v := raw["device_saves"]; v != nil {
			c.SaveSpace = ""
			if *v == "true" {
				c.SaveSpace = "device"
			}
		}
		if v := raw["hidden_games"]; v != nil {
			c.HiddenGames = nil
			for _, g := range strings.Split(*v, ",") {
				if g = strings.TrimSpace(g); config.ParseGame(g) == g {
					c.HiddenGames = append(c.HiddenGames, g)
				}
			}
		}
		// Per-game settings: "<game>.basedir", "<game>.port", "<game>.args", "build.data.<slug>".
		for key, v := range raw {
			g, field, ok := strings.Cut(key, ".")
			if !ok || v == nil || g == config.GameDoom || config.ParseGame(g) != g {
				continue
			}
			gs := c.Settings(g)
			val := strings.TrimSpace(*v)
			switch {
			case field == "basedir" && g != config.GameBuild:
				gs.BaseDir = val
			case field == "port":
				gs.Port = val
			case field == "args":
				gs.Args = val
			case g == config.GameBuild && strings.HasPrefix(field, "data."):
				slug := strings.TrimPrefix(field, "data.")
				if build.GameBySlug(slug) == nil {
					continue
				}
				if gs.DataDirs == nil {
					gs.DataDirs = map[string]string{}
				}
				if val == "" {
					delete(gs.DataDirs, slug)
				} else {
					gs.DataDirs[slug] = val
				}
			}
		}
	})
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) postSync(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Selected    []string `json:"selected"`
		DeleteFiles bool     `json:"delete_files"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.Ctl.Start(in.Selected, in.DeleteFiles); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"started": true})
}

func (s *Server) postCancel(w http.ResponseWriter, r *http.Request) {
	s.Ctl.Cancel()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// postAnswer answers what the running sync asks (job.ask).
func (s *Server) postAnswer(w http.ResponseWriter, r *http.Request) {
	var in struct{ Yes bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": s.Ctl.Answer(in.Yes)})
}

// quakePorts lists the configured Quake ports for the page: label and whether it can start.
func quakePorts(cfg config.Config) []map[string]any {
	out := []map[string]any{}
	for _, p := range cfg.Quake.Ports {
		out = append(out, map[string]any{"label": p.Label(), "problem": p.Problem()})
	}
	return out
}

func (s *Server) postGame(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Game string `json:"game"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if config.ParseGame(in.Game) != in.Game || syncer.ForGame(in.Game) == nil {
		fail(w, 400, errors.New("game must be doom, quake, quake2, halflife or build"))
		return
	}
	if s.Ctl.Job().Running {
		fail(w, http.StatusConflict, errors.New("a sync is running"))
		return
	}
	if err := s.Ctl.SetGame(in.Game); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"game": in.Game, "selected": s.Ctl.Selected()})
}

func (s *Server) postQuakeScan(w http.ResponseWriter, r *http.Request) {
	added, err := s.Ctl.ScanQuakePorts()
	if err != nil {
		fail(w, 500, err)
		return
	}
	if added == nil {
		added = []string{}
	}
	writeJSON(w, 200, map[string]any{"added": added})
}

// getConflicts lists the saves that changed here and on the server.
func (s *Server) getConflicts(w http.ResponseWriter, r *http.Request) {
	p, _, err := s.Ctl.CheckSaves(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	if p.Items == nil {
		p.Items = []savesync.Conflict{}
	}
	writeJSON(w, 200, p.Items)
}

// postSettle keeps this device's version of one of them, or takes the server's.
func (s *Server) postSettle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string `json:"id"`
		Keep string `json:"keep"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if in.ID == "" || in.Keep != "device" && in.Keep != "server" {
		fail(w, 400, errors.New("id and keep (device or server) are needed"))
		return
	}
	if err := s.Ctl.SettleSave(in.ID, in.Keep == "server"); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"started": true})
}
