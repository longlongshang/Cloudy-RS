package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The live tools reach a running Cloudy through the socket it listens on
// (internal/app/automation_server.go): the
// listener's own Cloudy-RS, signed in, at %TEMP%\cloudy-rs-automation.sock, or
// one this server started.

const automationProtocol = 4

type appAction struct {
	Action     string         `json:"action" jsonschema:"A command of the connected Cloudy: app_session(status) lists them as app.actions, with what each takes and does; also play_sample"`
	Window     string         `json:"window,omitempty" jsonschema:"main (default), mini, or lyrics"`
	Page       string         `json:"page,omitempty" jsonschema:"Page for navigate: one of app.pages in app_session(status)"`
	ID         int64          `json:"id,omitempty" jsonschema:"Entity ID for playlist, album, artist, user, or podcast"`
	Query      string         `json:"query,omitempty" jsonschema:"Search text when navigating to search"`
	Paths      []string       `json:"paths,omitempty" jsonschema:"Absolute paths for play_files"`
	PositionMS *int64         `json:"position_ms,omitempty" jsonschema:"Target time for seek, in milliseconds"`
	Volume     *float64       `json:"volume,omitempty" jsonschema:"Volume for set_volume, from 0 to 1"`
	Enabled    *bool          `json:"enabled,omitempty" jsonschema:"Show or hide the desktop lyrics for set_desktop_lyrics"`
	Focus      bool           `json:"focus,omitempty" jsonschema:"For show and restore: also bring the window to the front and take the keyboard. Off by default: the window shows without disturbing what the user works in"`
	Index      *int           `json:"index,omitempty" jsonschema:"Zero-based position in app_state.queue for play_queue_item"`
	Width      int            `json:"width,omitempty" jsonschema:"Content width for resize, in DIPs"`
	Height     int            `json:"height,omitempty" jsonschema:"Content height for resize, in DIPs"`
	Args       map[string]any `json:"args,omitempty" jsonschema:"What a command takes beyond the fields above, as its app.actions entry says; passed to Cloudy as is"`
}

type runtimeRequest struct {
	appAction
	UI *uiInput `json:"ui,omitempty"`
}

func runtimeCommand(action string) runtimeRequest {
	return runtimeRequest{appAction: appAction{Action: action}}
}

type uiPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type uiInput struct {
	Action  string    `json:"action" jsonschema:"click, double_click, right_click, move, drag, scroll, key, type; tap, long_press or swipe for a finger on a touchscreen; or an action returned by ui_inspect"`
	Window  string    `json:"window,omitempty" jsonschema:"main (default), mini, or lyrics"`
	Element string    `json:"element,omitempty" jsonschema:"Element ID from ui_inspect (a string); alternatively specify a point"`
	Point   *uiPoint  `json:"point,omitempty" jsonschema:"Coordinates in window content DIPs"`
	Path    []uiPoint `json:"path,omitempty" jsonschema:"Points for drag or swipe, starting with pointer or finger down and ending with it lifted"`
	DX      float64   `json:"dx,omitempty" jsonschema:"Scroll distance in DIPs; positive is right"`
	DY      float64   `json:"dy,omitempty" jsonschema:"Scroll distance in DIPs; positive is down"`
	Key     string    `json:"key,omitempty" jsonschema:"Key name, for example Escape, Enter, Tab, F11, or a letter"`
	Mods    []string  `json:"mods,omitempty" jsonschema:"Optional key modifiers: ctrl, shift, alt, super"`
	Text    string    `json:"text,omitempty" jsonschema:"Unicode text for type or set_value"`
}

type appInfo struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	PID      int    `json:"pid"`
	Exe      string `json:"exe"`
	Isolated bool   `json:"isolated"`
	RustCore bool   `json:"rust_core"`
	// Actions and Pages come from the Cloudy reached: its commands, with
	// what each takes and does, and the pages navigate opens. A command
	// added to Cloudy works here without rebuilding this server.
	Actions []struct {
		Name  string `json:"name"`
		About string `json:"about"`
	} `json:"actions,omitempty"`
	Pages []string `json:"pages,omitempty"`
}

type runtimeResponse struct {
	Error    string          `json:"error"`
	Protocol int             `json:"protocol"`
	App      *appInfo        `json:"app"`
	State    json.RawMessage `json:"state"`
	UI       json.RawMessage `json:"ui"`
	PNG      []byte          `json:"png"`
}

// sessionInput is app_session's.
type sessionInput struct {
	Action     string `json:"action" jsonschema:"start (connect, launching Cloudy if needed), status, or stop"`
	Profile    string `json:"profile,omitempty" jsonschema:"mine (default): your own Cloudy, signed in to your account; isolated: a fresh signed-out profile built from the worktree"`
	Source     string `json:"source,omitempty" jsonschema:"When start must launch your Cloudy: installed (default) or worktree (build the configured worktree and run it on your data)"`
	Background bool   `json:"background,omitempty" jsonschema:"Launch hidden in the tray, if start must launch your Cloudy; tools work while it is hidden or minimized either way"`
	Visible    bool   `json:"visible,omitempty" jsonschema:"Isolated profile: show its window; by default it starts hidden in the tray (its tray icon shows)"`
	Audible    bool   `json:"audible,omitempty" jsonschema:"Isolated profile: play sound (volume 8%); by default it is muted (volume 0)"`
}

// appConn is a connection to a Cloudy's socket.
type appConn struct {
	conn    net.Conn
	scanner *bufio.Scanner
	info    appInfo
	socket  string
}

// launched is a Cloudy this server started.
type launched struct {
	cmd   *exec.Cmd
	stdin io.Closer // an isolated profile quits as it closes
	done  chan struct{}
	dir   string
	log   string
}

func (p *launched) alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

type liveRuntime struct {
	cfg      settings
	lease    chan struct{}
	conn     *appConn
	isolated *launched
	// testing is set once an isolated profile was started: the tools never
	// fall back to the listener's own Cloudy, and its account, then.
	testing bool
}

func newLiveRuntime(cfg settings) *liveRuntime {
	return &liveRuntime{cfg: cfg, lease: make(chan struct{}, 1)}
}

func (r *liveRuntime) lock(ctx context.Context) error {
	select {
	case r.lease <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *liveRuntime) unlock() { <-r.lease }

// close lets go of the connection, and quits an isolated profile.
func (r *liveRuntime) close() {
	if r.conn != nil {
		r.conn.conn.Close()
		r.conn = nil
	}
	if p := r.isolated; p != nil {
		p.stdin.Close()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		r.isolated = nil
	}
}

// mySocket is where the listener's own Cloudy listens.
func mySocket() (string, error) {
	if p := os.Getenv("CLOUDY_AUTOMATION_SOCKET"); p != "" {
		return p, nil
	}
	// The temporary folder, as Cloudy's (internal/app/automation_server.go).
	return filepath.Join(os.TempDir(), "cloudy-rs-automation.sock"), nil
}

// dial connects to the Cloudy at socket and greets it.
func dial(ctx context.Context, socket string) (*appConn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	c := &appConn{conn: conn, scanner: bufio.NewScanner(conn), socket: socket}
	c.scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	reply, err := c.call(ctx, runtimeCommand("hello"), 10*time.Second)
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	if err == nil && (reply.Protocol != automationProtocol || reply.App == nil) {
		err = fmt.Errorf("Cloudy speaks automation protocol %d, this server %d: rebuild one of them", reply.Protocol, automationProtocol)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	c.info = *reply.App
	return c, nil
}

func (c *appConn) call(ctx context.Context, req runtimeRequest, limit time.Duration) (runtimeResponse, error) {
	deadline := time.Now().Add(limit)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
	defer c.conn.SetDeadline(time.Time{})
	var reply runtimeResponse
	if err := json.NewEncoder(c.conn).Encode(req); err != nil {
		return reply, err
	}
	if !c.scanner.Scan() {
		if err := c.scanner.Err(); err != nil {
			return reply, err
		}
		return reply, io.EOF
	}
	return reply, json.Unmarshal(c.scanner.Bytes(), &reply)
}

func (r *liveRuntime) report() map[string]any {
	if r.conn == nil {
		return map[string]any{"connected": false}
	}
	out := map[string]any{"connected": true, "app": r.conn.info, "socket": r.conn.socket}
	if p := r.isolated; p != nil {
		out["directory"], out["log"] = p.dir, p.log
	}
	return out
}

func (r *liveRuntime) session(ctx context.Context, in sessionInput) (map[string]any, error) {
	if err := r.lock(ctx); err != nil {
		return nil, err
	}
	defer r.unlock()
	switch in.Action {
	case "stop":
		r.close()
		return r.report(), nil
	case "status":
		if r.conn != nil {
			if _, err := r.conn.call(ctx, runtimeCommand("state"), 5*time.Second); err != nil {
				r.close()
			}
		}
		return r.report(), nil
	case "start":
	default:
		return nil, errors.New("session action must be start, status, or stop")
	}
	switch in.Profile {
	case "", "mine":
		r.testing = false
		if r.conn != nil && !r.conn.info.Isolated {
			return r.report(), nil
		}
		r.close()
		if err := r.startMine(ctx, in); err != nil {
			return nil, err
		}
	case "isolated":
		r.testing = true
		r.close()
		if err := r.startIsolated(ctx, in); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("profile must be mine or isolated")
	}
	return r.report(), nil
}

// startMine connects to the listener's own Cloudy, launching it first if
// it is not running.
func (r *liveRuntime) startMine(ctx context.Context, in sessionInput) error {
	socket, err := mySocket()
	if err != nil {
		return err
	}
	if c, err := dial(ctx, socket); err == nil {
		r.conn = c
		return nil
	}
	if running := cloudyProcesses(); len(running) > 0 {
		return fmt.Errorf("Cloudy is running (%s) but not listening for AI control: it is a version from before AI control; update it, or quit it from its tray icon and start again with source worktree", strings.Join(running, ", "))
	}
	var exe string
	var env []string
	switch in.Source {
	case "", "installed":
		local, err := os.UserCacheDir() // %LOCALAPPDATA%
		if err != nil {
			return err
		}
		exe = filepath.Join(local, "Programs", "Cloudy-RS", "Cloudy-RS.exe")
		if _, err := os.Stat(exe); err != nil {
			return fmt.Errorf("installed Cloudy not found at %s: use source worktree", exe)
		}
	case "worktree":
		if exe, err = r.cfg.buildCloudy(ctx); err != nil {
			return err
		}
		env = append(os.Environ(), "CLOUDY_RESOURCES="+filepath.Join(r.cfg.root, "resources"))
	default:
		return errors.New("source must be installed or worktree")
	}
	var args []string
	if in.Background {
		args = append(args, "--hidden")
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = env
	// The listener's app outlives this server: out of its job, when the
	// client that started the server kills the job as it ends.
	cmd, err = startDetached(cmd)
	if err != nil {
		return err
	}
	go cmd.Wait()
	c, err := waitForSocket(ctx, socket, nil)
	if err != nil {
		return fmt.Errorf("started %s, but it does not listen for AI control (a version from before it): %w", exe, err)
	}
	r.conn = c
	return nil
}

// startIsolated builds the worktree and runs it on a profile of its own,
// signed out, beside the listener's Cloudy; it quits with this server.
func (r *liveRuntime) startIsolated(ctx context.Context, in sessionInput) error {
	exe, err := r.cfg.buildCloudy(ctx)
	if err != nil {
		return err
	}
	base := filepath.Join(r.cfg.state, "live")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(base, "s-")
	if err != nil {
		return err
	}
	id := strings.TrimPrefix(filepath.Base(dir), "s-")
	// Unix socket paths take about 100 bytes: the temporary folder's.
	socket := filepath.Join(os.TempDir(), "cloudy-mcp-"+id+".sock")
	logPath := filepath.Join(dir, "cloudy.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer logFile.Close()
	// Out of sight and silent unless asked: it runs beside what the user
	// works in and listens to. Its tray icon shows.
	var args []string
	if !in.Visible {
		args = append(args, "--hidden")
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CLOUDY_MCP_PROFILE="+filepath.Join(dir, "profile"), "CLOUDY_MCP_SESSION="+id,
		"CLOUDY_AUTOMATION_SOCKET="+socket, "CLOUDY_RESOURCES="+filepath.Join(r.cfg.root, "resources"))
	if in.Audible {
		cmd.Env = append(cmd.Env, "CLOUDY_MCP_AUDIBLE=1")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		return err
	}
	p := &launched{cmd: cmd, stdin: stdin, done: make(chan struct{}), dir: dir, log: logPath}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	r.isolated = p
	c, err := waitForSocket(ctx, socket, p)
	if err != nil {
		r.close()
		return fmt.Errorf("isolated Cloudy did not start (%s): %w", logPath, err)
	}
	r.conn = c
	return nil
}

// waitForSocket connects to a Cloudy starting up.
func waitForSocket(ctx context.Context, socket string, p *launched) (*appConn, error) {
	deadline := time.Now().Add(40 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		if p != nil && !p.alive() {
			return nil, errors.New("Cloudy exited")
		}
		c, err := dial(ctx, socket)
		if err == nil {
			return c, nil
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return nil, last
}

// cloudyProcesses lists the Cloudy processes running, by image name.
func cloudyProcesses() []string {
	out, err := quiet(exec.Command("tasklist", "/fo", "csv", "/nh")).Output()
	if err != nil {
		return nil
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ",")
		if len(fields) < 2 {
			continue
		}
		name := strings.Trim(fields[0], `" `)
		if strings.EqualFold(name, "Cloudy-RS.exe") {
			found = append(found, name+" "+strings.Trim(fields[1], `" `))
		}
	}
	return found
}

var semver = regexp.MustCompile(`"version"\s*:\s*"(\d+)\.(\d+)\.(\d+)`)

// buildCloudy builds the configured worktree as the listener's Cloudy (its
// name and identifier, so its data and sign-in), versioned just past the
// worktree's so that it offers no update to the release.
func (cfg settings) buildCloudy(ctx context.Context) (string, error) {
	conf, err := os.ReadFile(filepath.Join(cfg.root, "mygo.json"))
	if err != nil {
		return "", err
	}
	var meta struct{ Name, Identifier string }
	if err := json.Unmarshal(conf, &meta); err != nil {
		return "", err
	}
	m := semver.FindSubmatch(conf)
	if m == nil || meta.Name == "" || meta.Identifier == "" {
		return "", errors.New("mygo.json lacks a name, identifier or version")
	}
	patch, _ := strconv.Atoi(string(m[3]))
	version := fmt.Sprintf("%s.%s.%d-dev", m[1], m[2], patch+1)
	bin := filepath.Join(cfg.state, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return "", err
	}
	// A Cloudy running from the last build holds its file, which Windows
	// lets rename but not replace: it moves aside, and goes once it quit.
	old, _ := filepath.Glob(filepath.Join(bin, "Cloudy MCP.old-*.exe"))
	for _, f := range old {
		_ = os.Remove(f)
	}
	out := filepath.Join(bin, "Cloudy MCP.exe")
	if _, err := os.Stat(out); err == nil {
		_ = os.Rename(out, filepath.Join(bin, fmt.Sprintf("Cloudy MCP.old-%d.exe", time.Now().UnixNano())))
	}
	env, err := cfg.goEnv(filepath.Join(cfg.state, "build-home"))
	if err != nil {
		return "", err
	}
	pkg := "github.com/egoist/mygo."
	// production=1, as mygo build links it: a development build keeps its
	// sign-in in a file of its own, not the keychain the release reads.
	ldflags := fmt.Sprintf("-H=windowsgui -X %sproduction=1 -X '%spackageName=%s' -X %spackageVersion=%s -X %spackageIdentifier=%s",
		pkg, pkg, meta.Name, pkg, version, pkg, meta.Identifier)
	// The isolated test binary lives outside the packaged app. Use the
	// same core staged by the Rust build, if available.
	core := filepath.Join(cfg.root, "resources", "windows-amd64", "cloudy_core.dll")
	if _, err := os.Stat(core); err == nil {
		ldflags += " -X 'netease-music-mygo/internal/rustcore.linkedLibrary=" + core + "'"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := quiet(exec.CommandContext(ctx, cfg.goBinary, "build", "-trimpath", "-ldflags", ldflags, "-o", out, "."))
	cmd.Dir, cmd.Env = cfg.root, env
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building %s: %v\n%s", cfg.root, err, tail(string(output), 3000))
	}
	return out, nil
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// invoke sends a request to the connected Cloudy, connecting to the
// listener's own first if no session was started.
func (r *liveRuntime) invoke(ctx context.Context, req runtimeRequest) (runtimeResponse, error) {
	if err := r.lock(ctx); err != nil {
		return runtimeResponse{}, err
	}
	defer r.unlock()
	if r.conn == nil && r.testing {
		return runtimeResponse{}, errors.New("the isolated Cloudy is gone: call app_session start again (profile isolated, or mine for your own)")
	}
	if r.conn == nil {
		socket, err := mySocket()
		if err != nil {
			return runtimeResponse{}, err
		}
		if r.conn, err = dial(ctx, socket); err != nil {
			r.conn = nil
			return runtimeResponse{}, errors.New("no Cloudy is listening for AI control: call app_session with action start (it can launch Cloudy, in the background too)")
		}
	}
	if req.Action == "play_sample" {
		dir := filepath.Join(r.cfg.state, "samples")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return runtimeResponse{}, err
		}
		req.Action, req.Paths = "play_files", nil
		for i, hz := range []float64{220, 330} {
			path := filepath.Join(dir, fmt.Sprintf("MCP Sample %c.wav", 'A'+i))
			if err := writeSample(path, hz); err != nil {
				return runtimeResponse{}, err
			}
			req.Paths = append(req.Paths, path)
		}
	}
	reply, err := r.conn.call(ctx, req, 60*time.Second)
	if err != nil {
		r.close()
		return reply, fmt.Errorf("lost the connection to Cloudy: %w", err)
	}
	if reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return reply, err
}

func writeSample(path string, hz float64) error {
	const rate = 22050
	const frames = rate * 45
	wav := make([]byte, 44+frames*2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], frames*2)
	for i := range frames {
		fade := min(1, float64(min(i, frames-1-i))/(rate/25))
		sample := int16(2400 * fade * math.Sin(2*math.Pi*hz*float64(i)/rate))
		binary.LittleEndian.PutUint16(wav[44+i*2:], uint16(sample))
	}
	return os.WriteFile(path, wav, 0o600)
}
