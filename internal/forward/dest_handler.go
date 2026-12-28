package forward

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/asc"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	forwardmoq "github.com/bluenviron/mediamtx/internal/forward/moq"
	forwardrtmp "github.com/bluenviron/mediamtx/internal/forward/rtmp"
	forwardrtsp "github.com/bluenviron/mediamtx/internal/forward/rtsp"
	forwardsrt "github.com/bluenviron/mediamtx/internal/forward/srt"
	forwardwebrtc "github.com/bluenviron/mediamtx/internal/forward/webrtc"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/protocols/srt"
	"github.com/bluenviron/mediamtx/internal/stream"
)

const retryPause = 5 * time.Second

var errTerminated = errors.New("terminated")

func destURLForLog(dest string) string {
	if strings.HasPrefix(dest, "srt://") {
		var u srt.URL
		err := u.Parse(dest)
		if err != nil {
			return "<invalid URL>"
		}

		u.Query.Del("streamid")
		u.Query.Del("passphrase")

		return u.String()
	}

	u, err := url.Parse(dest)
	if err != nil {
		return "<invalid URL>"
	}
	u.User = nil

	switch u.Scheme {
	case "rtmp", "rtmps":
		u.Fragment = ""
	}

	return u.String()
}

func resolveDest(dest string, pathName string, matches []string) string {
	out := strings.ReplaceAll(dest, "$MTX_PATH", pathName)

	for i := len(matches) - 1; i >= 1; i-- {
		out = strings.ReplaceAll(out, "$G"+strconv.FormatInt(int64(i), 10), matches[i])
	}

	return out
}

func destType(dest conf.ForwardDest) defs.APIForwardDestType {
	if dest.ASCURL != "" {
		return defs.APIForwardDestTypeRTMP
	}

	return destTypeFromURL(dest.Dest)
}

func destTypeFromURL(dest string) defs.APIForwardDestType {
	switch {
	case strings.HasPrefix(dest, "rtmp://"), strings.HasPrefix(dest, "rtmps://"):
		return defs.APIForwardDestTypeRTMP

	case strings.HasPrefix(dest, "rtsp://"), strings.HasPrefix(dest, "rtsps://"),
		strings.HasPrefix(dest, "rtsp+http://"), strings.HasPrefix(dest, "rtsps+http://"),
		strings.HasPrefix(dest, "rtsp+ws://"), strings.HasPrefix(dest, "rtsps+ws://"):
		return defs.APIForwardDestTypeRTSP

	case strings.HasPrefix(dest, "srt://"):
		return defs.APIForwardDestTypeSRT

	case strings.HasPrefix(dest, "moqt://"):
		return defs.APIForwardDestTypeMoQ

	case strings.HasPrefix(dest, "whip://"), strings.HasPrefix(dest, "whips://"):
		return defs.APIForwardDestTypeWebRTC

	default:
		panic("should not happen")
	}
}

func destProtocol(dest conf.ForwardDest) defs.APIForwardDestProtocol { //nolint:staticcheck
	if dest.ASCURL != "" {
		return defs.APIForwardDestProtocolRTMPS
	}

	return destProtocolFromURL(dest.Dest)
}

func destProtocolFromURL(dest string) defs.APIForwardDestProtocol { //nolint:staticcheck
	switch {
	case strings.HasPrefix(dest, "rtmp://"):
		return defs.APIForwardDestProtocolRTMP

	case strings.HasPrefix(dest, "rtmps://"):
		return defs.APIForwardDestProtocolRTMPS

	case strings.HasPrefix(dest, "rtsp://"), strings.HasPrefix(dest, "rtsp+http://"),
		strings.HasPrefix(dest, "rtsp+ws://"):
		return defs.APIForwardDestProtocolRTSP

	case strings.HasPrefix(dest, "rtsps://"), strings.HasPrefix(dest, "rtsps+http://"),
		strings.HasPrefix(dest, "rtsps+ws://"):
		return defs.APIForwardDestProtocolRTSPS

	case strings.HasPrefix(dest, "srt://"):
		return defs.APIForwardDestProtocolSRT

	case strings.HasPrefix(dest, "moqt://"):
		return defs.APIForwardDestProtocolMoQ

	case strings.HasPrefix(dest, "whip://"):
		return defs.APIForwardDestProtocolWHIP

	case strings.HasPrefix(dest, "whips://"):
		return defs.APIForwardDestProtocolWHIPS

	default:
		panic("should not happen")
	}
}

// DestHandler manages a forward destination.
type DestHandler struct {
	Pos               int
	Conf              conf.ForwardDest
	ReadTimeout       conf.Duration
	WriteTimeout      conf.Duration
	UDPMaxPayloadSize uint64
	PathName          string
	Matches           []string
	ASCStore          *asc.Store
	Parent            logger.Writer

	ctx       context.Context
	ctxCancel func()

	uuid       uuid.UUID
	created    time.Time
	typ        defs.APIForwardDestType
	protocol   defs.APIForwardDestProtocol //nolint:staticcheck
	mutex      sync.RWMutex
	state      defs.APIForwardDestState
	lastError  string
	activeDest Dest

	done chan struct{}
}

func (h *DestHandler) initialize() {
	h.uuid = uuid.New()
	h.created = time.Now()
	h.typ = destType(h.Conf)
	h.protocol = destProtocol(h.Conf)
	h.state = defs.APIForwardDestStateIdle
}

func (h *DestHandler) start(strm *stream.Stream) {
	h.Log(logger.Debug, nil, "starting")
	h.ctx, h.ctxCancel = context.WithCancel(context.Background())
	h.done = make(chan struct{})
	go h.run(strm)
}

func (h *DestHandler) stop() {
	h.Log(logger.Debug, nil, "stopping")
	h.ctxCancel()
	<-h.done
}

// ID returns the ID.
func (h *DestHandler) ID() uuid.UUID {
	return h.uuid
}

func (h *DestHandler) setPos(pos int) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.Pos = pos
}

func (h *DestHandler) getPos() int {
	h.mutex.RLock()
	defer h.mutex.RUnlock()
	return h.Pos
}

// Log implements logger.Writer.
func (h *DestHandler) Log(level logger.Level, tags []string, format string, args ...any) {
	id := hex.EncodeToString(h.uuid[:4])
	h.mutex.RLock()
	proto := h.protocol
	pos := h.Pos
	h.mutex.RUnlock()
	tag := fmt.Sprintf("%s dest %d %s", strings.ToUpper(string(proto)), pos, id)
	h.Parent.Log(level, append([]string{tag}, tags...), format, args...)
}

func (h *DestHandler) run(strm *stream.Stream) {
	defer close(h.done)

	defer func() {
		h.mutex.Lock()
		h.state = defs.APIForwardDestStateIdle
		h.mutex.Unlock()
	}()

	if h.Conf.ASCURL != "" {
		h.runASC(strm)
		return
	}

	for {
		h.mutex.Lock()
		h.state = defs.APIForwardDestStateForwarding
		h.lastError = ""
		h.mutex.Unlock()

		resolvedDest := resolveDest(h.Conf.Dest, h.PathName, h.Matches)
		_, err := h.runOnceWithCancel(strm, resolvedDest, "", nil)
		if errors.Is(err, errTerminated) {
			return
		}

		h.mutex.Lock()
		h.state = defs.APIForwardDestStateError
		h.lastError = err.Error()
		h.mutex.Unlock()

		h.Log(logger.Error, nil, "%s", err.Error())

		timer := time.NewTimer(retryPause)
		select {
		case <-timer.C:
		case <-h.ctx.Done():
			timer.Stop()
			return
		}
	}
}

func (h *DestHandler) runASC(strm *stream.Stream) {
	waitingLogged := false
	wasForwarding := false

	for {
		if h.ASCStore == nil {
			h.Log(logger.Warn, nil, "ASC store is not available")
			<-h.ctx.Done()
			return
		}

		entry, ok, waitCh, cancelWatch := h.ASCStore.Watch(h.PathName, h.Conf)
		if !ok {
			h.mutex.Lock()
			h.state = defs.APIForwardDestStateIdle
			h.lastError = ""
			h.mutex.Unlock()

			if !waitingLogged {
				if wasForwarding {
					h.Log(logger.Info, nil, "ASC configuration cleared, waiting for new configuration")
				} else {
					h.Log(logger.Info, nil, "waiting for ASC configuration")
				}
				waitingLogged = true
			}
			wasForwarding = false

			select {
			case <-waitCh:
				cancelWatch()
				continue
			case <-h.ctx.Done():
				cancelWatch()
				return
			}
		}

		if wasForwarding {
			h.Log(logger.Info, nil, "ASC configuration updated, reconnecting")
		}
		waitingLogged = false
		wasForwarding = true

		h.mutex.Lock()
		h.protocol = destProtocolFromURL(entry.URL)
		h.state = defs.APIForwardDestStateForwarding
		h.lastError = ""
		h.mutex.Unlock()

		superseded, err := h.runOnceWithCancel(strm, entry.URL, entry.ConfigID, waitCh)
		cancelWatch()

		if errors.Is(err, errTerminated) {
			return
		}
		if superseded {
			continue
		}

		wasForwarding = false

		h.mutex.Lock()
		h.state = defs.APIForwardDestStateError
		h.lastError = err.Error()
		h.mutex.Unlock()

		h.Log(logger.Error, nil, "%s", err.Error())

		newEntry, newOk, retryWaitCh, cancelRetryWatch := h.ASCStore.Watch(h.PathName, h.Conf)
		if !newOk || newEntry.Generation != entry.Generation {
			cancelRetryWatch()
			continue
		}
		timer := time.NewTimer(retryPause)
		select {
		case <-timer.C:
			cancelRetryWatch()
		case <-retryWaitCh:
			timer.Stop()
			cancelRetryWatch()
		case <-h.ctx.Done():
			timer.Stop()
			cancelRetryWatch()
			return
		}
	}
}

func (h *DestHandler) runOnceWithCancel(
	strm *stream.Stream,
	resolvedDest string,
	ascConfigID string,
	supersedeCh <-chan struct{},
) (bool, error) {
	var dest Dest

	switch h.typ {
	case defs.APIForwardDestTypeRTMP:
		dest = &forwardrtmp.Dest{
			Stream:          strm,
			Dest:            resolvedDest,
			DestFingerprint: h.Conf.DestFingerprint,
			WriteTimeout:    h.WriteTimeout,
			Parent:          h,
		}

	case defs.APIForwardDestTypeRTSP:
		dest = &forwardrtsp.Dest{
			Stream:            strm,
			Dest:              resolvedDest,
			DestFingerprint:   h.Conf.DestFingerprint,
			ReadTimeout:       h.ReadTimeout,
			WriteTimeout:      h.WriteTimeout,
			UDPMaxPayloadSize: h.UDPMaxPayloadSize,
			Parent:            h,
		}

	case defs.APIForwardDestTypeSRT:
		dest = &forwardsrt.Dest{
			Stream:            strm,
			Dest:              resolvedDest,
			WriteTimeout:      h.WriteTimeout,
			UDPMaxPayloadSize: h.UDPMaxPayloadSize,
			Parent:            h,
		}

	case defs.APIForwardDestTypeMoQ:
		dest = &forwardmoq.Dest{
			Stream:            strm,
			Dest:              resolvedDest,
			DestFingerprint:   h.Conf.DestFingerprint,
			Transport:         h.Conf.MoQTransport,
			ReadTimeout:       h.ReadTimeout,
			WriteTimeout:      h.WriteTimeout,
			UDPMaxPayloadSize: h.UDPMaxPayloadSize,
			Parent:            h,
		}

	case defs.APIForwardDestTypeWebRTC:
		dest = &forwardwebrtc.Dest{
			Stream:            strm,
			Dest:              resolvedDest,
			DestFingerprint:   h.Conf.DestFingerprint,
			ReadTimeout:       h.ReadTimeout,
			BearerToken:       h.Conf.WHIPBearerToken,
			UDPMaxPayloadSize: h.UDPMaxPayloadSize,
			Parent:            h,
		}

	default:
		panic("should not happen")
	}

	switch {
	case h.Conf.ASCURL != "" && ascConfigID != "":
		h.Log(logger.Info, nil, "forwarding to '%s' (ASC config_id=%s)", destURLForLog(resolvedDest), ascConfigID)
	case h.Conf.ASCURL != "":
		h.Log(logger.Info, nil, "forwarding to '%s' (ASC)", destURLForLog(resolvedDest))
	default:
		h.Log(logger.Info, nil, "forwarding to '%s'", destURLForLog(resolvedDest))
	}

	h.mutex.Lock()
	h.activeDest = dest
	h.mutex.Unlock()

	defer func() {
		h.mutex.Lock()
		h.activeDest = nil
		h.mutex.Unlock()
	}()

	destCtx, destCtxCancel := context.WithCancel(context.Background())

	errChan := make(chan error)
	go func() {
		errChan <- dest.Run(destCtx)
	}()

	select {
	case err := <-errChan:
		destCtxCancel()
		return false, err

	case <-supersedeCh:
		destCtxCancel()
		<-errChan //nolint:errcheck
		if h.ctx.Err() != nil {
			return false, errTerminated
		}
		return true, nil

	case <-h.ctx.Done():
		destCtxCancel()
		<-errChan //nolint:errcheck
		return false, errTerminated
	}
}

// APIItem returns an API item.
func (h *DestHandler) APIItem() defs.APIForwardDest {
	h.mutex.RLock()
	defer h.mutex.RUnlock()

	info := defs.ForwardDestInfo{}
	if h.activeDest != nil {
		info = h.activeDest.Info()
	}

	return defs.APIForwardDest{
		ID:            h.uuid,
		Pos:           h.Pos,
		Created:       h.created,
		Conf:          h.Conf,
		Type:          h.typ,
		State:         h.state,
		LastError:     h.lastError,
		OutboundBytes: info.OutboundBytes,
		TypeSpecific:  info.TypeSpecific,
		Protocol:      h.protocol,
	}
}
