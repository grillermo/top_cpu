package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

//go:embed web/dist
var webDist embed.FS

type webServer struct {
	echo *echo.Echo
	addr string
}

func startWebServer(store *Store, host string, port int) (*webServer, error) {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.Use(middleware.Recover())

	e.GET("/api/services", handleServices(store))
	e.GET("/api/service-timeline", handleServiceTimeline(store))
	e.GET("/api/processes", handleProcesses(store))
	e.GET("/api/timeline", handleTimeline(store))

	assets, err := fs.Sub(webDist, "web/dist")
	if err != nil {
		return nil, err
	}
	e.GET("/*", echo.WrapHandler(spaHandler(http.FS(assets))))

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &webServer{echo: e, addr: "http://" + addr}
	go func() {
		if err := e.Server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			e.Logger.Errorf("top_cpu web: %v", err)
		}
	}()
	return srv, nil
}

func (s *webServer) Shutdown(ctx context.Context) error {
	return s.echo.Shutdown(ctx)
}

func (s *webServer) URL() string {
	return s.addr
}

func handleServices(store *Store) echo.HandlerFunc {
	return func(c echo.Context) error {
		start, end, err := parseTimeRange(c)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
		limit := queryInt(c, "limit", 100)
		services, err := store.QueryServices(start, end, limit)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, map[string]any{
			"start":    start,
			"end":      end,
			"services": services,
		})
	}
}

func handleServiceTimeline(store *Store) echo.HandlerFunc {
	return func(c echo.Context) error {
		start, end, err := parseTimeRange(c)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
		limit := queryInt(c, "limit", 10)
		buckets := queryInt(c, "buckets", 168)
		series, err := store.QueryServiceTimeline(start, end, limit, buckets)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, map[string]any{
			"start":  start,
			"end":    end,
			"series": series,
		})
	}
}

func handleProcesses(store *Store) echo.HandlerFunc {
	return func(c echo.Context) error {
		start, end, err := parseTimeRange(c)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
		limit := queryInt(c, "limit", 0)
		excluded, err := webExclusions()
		if err != nil {
			return err
		}
		processes, err := store.QueryProcesses(start, end, c.QueryParam("q"), c.QueryParam("service"), limit, excluded)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, map[string]any{
			"start":     start,
			"end":       end,
			"processes": processes,
		})
	}
}

func handleTimeline(store *Store) echo.HandlerFunc {
	return func(c echo.Context) error {
		start, end, err := parseTimeRange(c)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
		limit := queryInt(c, "limit", 10)
		buckets := queryInt(c, "buckets", 168)
		excluded, err := webExclusions()
		if err != nil {
			return err
		}
		processIDs := c.QueryParams()["process_id"]
		if len(processIDs) == 0 {
			processIDs = c.QueryParams()["command_id"]
		}
		series, err := store.QueryTimeline(start, end, processIDs, c.QueryParam("service"), limit, buckets, excluded)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, map[string]any{
			"start":  start,
			"end":    end,
			"series": series,
		})
	}
}

func webExclusions() (map[string]struct{}, error) {
	return loadExclusions(excludedFilePath)
}

func parseTimeRange(c echo.Context) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	start := end.Add(-7 * 24 * time.Hour)
	var err error
	if raw := c.QueryParam("end"); raw != "" {
		end, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if raw := c.QueryParam("start"); raw != "" {
		start, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, errors.New("end must be after start")
	}
	return start.UTC(), end.UTC(), nil
}

func queryInt(c echo.Context, name string, fallback int) int {
	if raw := c.QueryParam(name); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			return n
		}
	}
	return fallback
}

func spaHandler(root http.FileSystem) http.Handler {
	files := http.FileServer(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			if f, err := root.Open(r.URL.Path[1:]); err == nil {
				f.Close()
				files.ServeHTTP(w, r)
				return
			}
		}
		r.URL.Path = "/"
		files.ServeHTTP(w, r)
	})
}
