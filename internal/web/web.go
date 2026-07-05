// Package web is the owner-facing frontend. Read-only, intended to sit
// behind a VPN or authenticating reverse proxy.
package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	"github.com/sajal/corpus/internal/timeline"
)

var page = template.Must(template.New("index").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>corpus</title>
<style>
  body { font-family: system-ui, sans-serif; display: flex; min-height: 100vh;
         margin: 0; align-items: center; justify-content: center; background: #111; color: #eee; }
  main { text-align: center; }
  h1 { font-weight: 300; letter-spacing: .3em; color: #888; font-size: 1rem; margin-bottom: 2rem; }
  #clock { font-size: 3.5rem; font-variant-numeric: tabular-nums; }
  #date, #tz { color: #888; margin-top: .5rem; }
</style>
</head>
<body>
<main>
  <h1>CORPUS</h1>
  <div id="clock">{{.Clock}}</div>
  <div id="date">{{.Date}}</div>
  <div id="tz">{{.TZ}} · UTC {{.UTC}}</div>
</main>
<script>
  const tz = {{.TZ}};
  function tick() {
    const now = new Date();
    document.getElementById("clock").textContent =
      now.toLocaleTimeString("en-GB", { timeZone: tz });
    document.getElementById("date").textContent =
      now.toLocaleDateString("en-GB", { timeZone: tz, weekday: "long", year: "numeric", month: "long", day: "numeric" });
  }
  tick();
  setInterval(tick, 1000);
</script>
</body>
</html>
`))

func NewHandler(tl *timeline.Timeline) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		local, name, err := tl.Now()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page.Execute(w, map[string]string{
			"Clock": local.Format("15:04:05"),
			"Date":  local.Format("Monday, 2 January 2006"),
			"TZ":    name,
			"UTC":   local.UTC().Format("15:04"),
		})
	})

	mux.HandleFunc("GET /api/localtime", func(w http.ResponseWriter, r *http.Request) {
		local, name, err := tl.Now()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"local_time": local.Format(time.RFC3339),
			"tz":         name,
			"utc_time":   local.UTC().Format(time.RFC3339),
		})
	})

	return mux
}
