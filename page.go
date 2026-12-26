package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"time"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/ffb"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
	"github.com/loom-racing/loom/sdk"
)

//go:embed static
var static embed.FS

var pageTemplate = template.Must(template.ParseFS(static, "static/page.html"))

// handler is the plugin's own router. loom shows it at /m/<module name>/.
func (w *wheel) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(rw http.ResponseWriter, r *http.Request) {
		sdk.UseLayout(rw)
		rw.Header().Set("Cache-Control", "no-store")
		if err := pageTemplate.Execute(rw, map[string]any{
			"Fields": protocol.Fields, "MaxTest": w.opts.MaxTestForce, "Version": version,
		}); err != nil {
			w.log.Error("render page", "err", err)
		}
	})
	mux.Handle("GET /static/", http.FileServerFS(static))
	mux.HandleFunc("GET /events", w.events)

	mux.HandleFunc("POST /set", action(func(q struct {
		Key          string
		Index, Value int
		Motor        bool
	}) (any, error) {
		return nil, w.set(q.Key, q.Index, q.Value, q.Motor)
	}))
	mux.HandleFunc("POST /stop", action(func(struct{}) (any, error) { return nil, w.emergencyStop() }))
	mux.HandleFunc("POST /resume", action(func(q struct{ Full bool }) (any, error) { return nil, w.resume(q.Full) }))
	mux.HandleFunc("POST /reverse-steering", action(func(struct{}) (any, error) { return nil, w.reverseSteering() }))
	mux.HandleFunc("POST /undo", action(func(struct{}) (any, error) { return nil, w.undo() }))
	mux.HandleFunc("POST /save", action(func(struct{}) (any, error) { return nil, w.command(protocol.CommandSave) }))
	mux.HandleFunc("POST /reboot", action(func(struct{}) (any, error) { return nil, w.command(protocol.CommandReboot) }))
	mux.HandleFunc("POST /center", action(func(struct{}) (any, error) { return nil, w.command(protocol.CommandResetCenter) }))
	mux.HandleFunc("POST /confirm-firmware", action(func(struct{}) (any, error) { w.confirmFirmware(); return nil, nil }))

	type name struct{ Name string }
	mux.HandleFunc("POST /presets/load", action(func(q name) (any, error) { return nil, w.loadPreset(q.Name) }))
	mux.HandleFunc("POST /presets/save", action(func(q name) (any, error) {
		defer w.changed()
		return nil, w.savePreset(q.Name)
	}))
	mux.HandleFunc("POST /presets/delete", action(func(q name) (any, error) {
		defer w.changed()
		return nil, w.presets.Delete(q.Name)
	}))

	mux.HandleFunc("POST /test/start", action(func(q struct {
		Kind     ffb.Kind
		Strength int
	}) (any, error) {
		return w.startTest(q.Kind, q.Strength)
	}))
	mux.HandleFunc("POST /test/renew", action(func(q struct{ ID int }) (any, error) {
		return map[string]bool{"running": w.tester.Renew(q.ID)}, nil
	}))
	mux.HandleFunc("POST /test/stop", action(func(struct{}) (any, error) { w.tester.Stop(); return nil, nil }))
	return mux
}

// action handles a JSON request. Errors are sent as {"error": "..."}.
func action[T any](f func(T) (any, error)) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		var q T
		err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 64<<10)).Decode(&q)
		var res any
		if err == nil {
			res, err = f(q)
		}
		if err != nil {
			rw.WriteHeader(http.StatusBadRequest)
			res = map[string]string{"error": err.Error()}
		}
		if res == nil {
			res = struct{}{}
		}
		json.NewEncoder(rw).Encode(res)
	}
}

// events streams "view" messages when something changes and "live" ones
// with the angle, torque and buttons, up to 30 times a second.
func (w *wheel) events(rw http.ResponseWriter, r *http.Request) {
	fl, ok := rw.(http.Flusher)
	if !ok {
		http.Error(rw, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/event-stream")
	rw.Header().Set("Cache-Control", "no-cache")
	send := func(event string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			w.log.Error("encode event", "err", err)
			return false
		}
		_, err = fmt.Fprintf(rw, "event: %s\ndata: %s\n\n", event, b)
		fl.Flush()
		return err == nil
	}

	tick := time.NewTicker(33 * time.Millisecond)
	defer tick.Stop()
	keepalive := time.NewTicker(10 * time.Second)
	defer keepalive.Stop()
	changes := w.waitChan() // before the first view, so no change is missed
	last := w.liveNow()
	if !send("view", w.view()) || !send("live", last) {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-changes:
			changes = w.waitChan()
			if !send("view", w.view()) {
				return
			}
		case <-tick.C:
			if l := w.liveNow(); !l.equal(last) {
				last = l
				if !send("live", l) {
					return
				}
			}
		case <-keepalive.C:
			fmt.Fprint(rw, ": keepalive\n\n")
			fl.Flush()
		}
	}
}
