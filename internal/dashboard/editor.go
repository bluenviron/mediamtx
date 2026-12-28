package dashboard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/protocolstats"
)

type command struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	YAML    string `json:"yaml"`
	Backup  string `json:"backup"`
}

type response struct {
	status int
	body   any
}

type request struct {
	command
	admin bool
	job   string
	reply chan response
	done  chan struct{}
}

func (r request) fail(status int, message string) {
	r.reply <- response{status, map[string]string{"error": message}}
}

// Editor lives across dashboard restarts. All mutable state belongs to the core loop.
type Editor struct {
	Stats    *protocolstats.Registry
	Requests chan request
	path     string
	key      uuid.UUID
	written  []byte
	jobs     []string
	results  map[string]string
}

// NewEditor creates a configuration editor bound to the active file.
func NewEditor(path string) *Editor {
	return &Editor{Requests: make(chan request), path: path, key: uuid.New(), results: make(map[string]string)}
}

func (e *Editor) serve(w http.ResponseWriter, r *http.Request, admin bool) {
	req := request{admin: admin, reply: make(chan response, 1), done: make(chan struct{})}
	defer close(req.done)
	switch r.Method {
	case http.MethodGet:
		req.job = r.URL.Query().Get("job")
	case http.MethodPost:
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !admin || r.Header.Get("X-MediaMTX-Config") != "1" || media != "application/json" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, configLimit*3)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&req.command) != nil || dec.Decode(&struct{}{}) != io.EOF ||
			!slices.Contains([]string{"validate", "apply", "save", "restore"}, req.Action) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	select {
	case e.Requests <- req:
	case <-r.Context().Done():
		return
	}
	select {
	case res := <-req.reply:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.status)
		_ = json.NewEncoder(w).Encode(res.body)
		if res.status == http.StatusAccepted {
			_ = http.NewResponseController(w).Flush()
		}
	case <-r.Context().Done():
	}
}

func (e *Editor) version(data []byte, c *conf.Conf) string {
	mac := hmac.New(sha256.New, e.key[:])
	mac.Write(data)
	mac.Write([]byte{0})
	_ = json.NewEncoder(mac).Encode(c)
	return hex.EncodeToString(mac.Sum(nil))
}

func overrides() []string {
	var names []string
	typ := reflect.TypeFor[conf.Conf]()
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		prefix, k, _ := strings.Cut(name, "_")
		if prefix != "MTX" && prefix != "RTSP" {
			continue
		}
		key, _, _ := strings.Cut(k, "_")
		for i := 0; i < typ.NumField(); i++ {
			if strings.EqualFold(typ.Field(i).Tag.Get("json"), key) {
				names = append(names, name)
				break
			}
		}
	}
	slices.Sort(names)
	return names
}

func (e *Editor) snapshot(r request, c *conf.Conf, data []byte, masked string, version string, writable bool) {
	// Do not expose free-form comments to ordinary monitoring users.
	if !r.admin && masked != "" {
		var obj map[string]any
		if yaml.Unmarshal([]byte(masked), &obj) == nil {
			buf, _ := yaml.Marshal(obj)
			masked = string(buf)
		} else {
			masked = ""
		}
	}
	var backups []string
	if writable {
		backups = e.backups()
	}
	diverged := false
	if masked != "" {
		fromDisk, err := conf.LoadBytes(data, nil)
		diverged = err != nil || e.version(data, fromDisk) != version
	}
	r.reply <- response{http.StatusOK, map[string]any{
		"yaml": masked, "version": version, "runtime": runtimeYAML(c),
		"writable": writable, "enabled": c.DashboardConfigWrite, "admin": r.admin,
		"backupEnabled": c.DashboardConfigBackup, "backups": backups, "overrides": overrides(),
		"diverged": diverged,
	}}
}

var unknownField = regexp.MustCompile(`^json: unknown field "([a-zA-Z0-9_.]{1,100})"$`)

// Parser errors can include source lines, passwords or values from the environment.
func validationMessage(err error) string {
	if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
		return "未知配置字段 " + m[1]
	}
	switch err.Error() {
	case "'writeQueueSize' must be a power of two", "'writeQueueSize' must be greater than zero":
		return "写入队列大小 writeQueueSize 必须是大于零的 2 的幂"
	case "'readTimeout' must be greater than zero", "'writeTimeout' must be greater than zero":
		return "读取和写入超时必须大于零"
	}
	return "MediaMTX 校验失败，请检查字段名称、类型和取值"
}

// Handle serializes validation and changes with the file watcher and Control API.
func (e *Editor) Handle(r request, c *conf.Conf, apply func(*conf.Conf) error) {
	if r.job != "" {
		msg, ok := e.results[r.job]
		if !ok {
			r.fail(http.StatusNotFound, "找不到操作结果，请重新读取配置")
			return
		}
		r.reply <- response{http.StatusOK, map[string]string{"error": msg}}
		return
	}
	_, enc := os.LookupEnv("MTX_CONFKEY")
	_, legacy := os.LookupEnv("RTSP_CONFKEY")
	var data []byte
	if !enc && !legacy {
		data, _ = readConfig(e.path)
	}
	masked, secrets, err := transformYAML(string(data), nil)
	writable := r.admin && c.DashboardConfigWrite && err == nil
	version := e.version(data, c)
	if r.Action == "" {
		e.snapshot(r, c, data, masked, version, writable)
		return
	}
	success := false
	defer func() { e.Stats.Record(r.Action, success) }()
	if !writable {
		r.fail(http.StatusForbidden, "当前配置只读")
		return
	}
	if r.Version != version {
		r.fail(http.StatusConflict, "配置已变更，请保留草稿并重新读取文件")
		return
	}
	var raw string
	if r.Backup != "" {
		if (r.Action != "restore" && r.Action != "validate") || !slices.Contains(e.backups(), r.Backup) {
			r.fail(http.StatusBadRequest, "备份不可用")
			return
		}
		buf, readErr := readConfig(filepath.Join(e.path+".backups", r.Backup))
		if readErr != nil {
			r.fail(http.StatusBadRequest, "备份读取失败")
			return
		}
		raw = string(buf)
	} else {
		if r.Action == "restore" || len(r.YAML) > configLimit {
			r.fail(http.StatusBadRequest, "无效的配置请求")
			return
		}
		raw, _, err = transformYAML(r.YAML, secrets)
		if err != nil {
			r.fail(http.StatusBadRequest, "YAML 无效，或脱敏占位符已移动")
			return
		}
	}
	preview, _, err := transformYAML(raw, nil)
	if err != nil || len(raw) > configLimit {
		r.fail(http.StatusBadRequest, "文件过大或存在无法安全脱敏的字段")
		return
	}
	next, err := conf.LoadBytes([]byte(raw), nil)
	if err != nil {
		r.fail(http.StatusBadRequest, validationMessage(err))
		return
	}
	if !next.Dashboard || next.DashboardAddress != c.DashboardAddress ||
		next.DashboardEncryption != c.DashboardEncryption ||
		next.DashboardServerCert != c.DashboardServerCert || next.DashboardServerKey != c.DashboardServerKey {
		r.fail(http.StatusBadRequest, "请在服务器上修改 Dashboard 监听或 TLS 设置")
		return
	}
	if r.Action == "validate" {
		success = true
		authChanged := !reflect.DeepEqual(c.AuthInternalUsers, next.AuthInternalUsers) ||
			c.AuthMethod != next.AuthMethod || c.AuthHTTPAddress != next.AuthHTTPAddress || c.AuthJWTJWKS != next.AuthJWTJWKS
		r.reply <- response{http.StatusOK, map[string]any{"preview": preview, "authChanged": authChanged}}
		return
	}
	var tmp string
	if r.Action != "apply" && !bytes.Equal(data, []byte(raw)) {
		tmp, err = e.stage([]byte(raw))
		if err != nil {
			r.fail(http.StatusInternalServerError, "无法在配置目录创建临时文件")
			return
		}
		defer os.Remove(tmp)
	}
	// A listener change can stop this very HTTP server. Flush a receipt first,
	// then report the outcome on the next authenticated connection.
	job := uuid.NewString()
	r.reply <- response{http.StatusAccepted, map[string]string{"job": job}}
	select {
	case <-r.done:
	case <-time.After(3 * time.Second):
		e.finish(job, "操作超时，未应用")
		return
	}
	msg := ""
	if err = apply(next); err != nil {
		msg = "热更新失败，请检查端口占用和服务日志"
	} else if tmp != "" && e.commit(tmp, data, []byte(raw), c.DashboardConfigBackup) != nil {
		msg = "写入失败，请检查文件版本和备份目录权限"
	}
	if msg != "" {
		if apply(c) != nil {
			msg += "。回滚失败，请立即检查服务器"
		} else {
			msg += "。已回滚至之前的运行配置"
		}
	}
	success = msg == ""
	e.finish(job, msg)
}

func (e *Editor) finish(job, msg string) {
	e.jobs = append(e.jobs, job)
	e.results[job] = msg
	if len(e.jobs) > 32 {
		delete(e.results, e.jobs[0])
		e.jobs = e.jobs[1:]
	}
}
