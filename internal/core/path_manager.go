package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"sync"

	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/auth"
	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/externalcmd"
	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/metrics"
	"github.com/bluenviron/mediamtx/internal/servers/hls"
)

func pathConfCanBeUpdated(oldPathConf *conf.Path, newPathConf *conf.Path) bool {
	clone := oldPathConf.Clone()

	clone.Name = newPathConf.Name
	clone.Regexp = newPathConf.Regexp
	clone.Forward = newPathConf.Forward

	clone.Record = newPathConf.Record
	clone.RecordPath = newPathConf.RecordPath
	clone.RecordFormat = newPathConf.RecordFormat
	clone.RecordPartDuration = newPathConf.RecordPartDuration
	clone.RecordMaxPartSize = newPathConf.RecordMaxPartSize
	clone.RecordSegmentDuration = newPathConf.RecordSegmentDuration
	clone.RecordDeleteAfter = newPathConf.RecordDeleteAfter

	clone.RPICameraBrightness = newPathConf.RPICameraBrightness
	clone.RPICameraContrast = newPathConf.RPICameraContrast
	clone.RPICameraSaturation = newPathConf.RPICameraSaturation
	clone.RPICameraSharpness = newPathConf.RPICameraSharpness
	clone.RPICameraExposure = newPathConf.RPICameraExposure
	clone.RPICameraFlickerPeriod = newPathConf.RPICameraFlickerPeriod
	clone.RPICameraAWB = newPathConf.RPICameraAWB
	clone.RPICameraAWBGains = newPathConf.RPICameraAWBGains
	clone.RPICameraDenoise = newPathConf.RPICameraDenoise
	clone.RPICameraShutter = newPathConf.RPICameraShutter
	clone.RPICameraMetering = newPathConf.RPICameraMetering
	clone.RPICameraGain = newPathConf.RPICameraGain
	clone.RPICameraEV = newPathConf.RPICameraEV
	clone.RPICameraFPS = newPathConf.RPICameraFPS
	clone.RPICameraTextOverlayEnable = newPathConf.RPICameraTextOverlayEnable
	clone.RPICameraTextOverlay = newPathConf.RPICameraTextOverlay
	clone.RPICameraIDRPeriod = newPathConf.RPICameraIDRPeriod
	clone.RPICameraBitrate = newPathConf.RPICameraBitrate

	return newPathConf.Equal(clone)
}

func availablePaths(paths map[string]*path) []defs.Path {
	var ret []defs.Path
	for _, pa := range paths {
		if pa.available {
			ret = append(ret, pa)
		}
	}
	return ret
}

type pathSetHLSServerRes struct {
	availablePaths []defs.Path
}

type pathSetHLSServerReq struct {
	s   *hls.Server
	res chan pathSetHLSServerRes
}

type pathManagerAuthManager interface {
	Authenticate(req *auth.Request) (*auth.Result, *auth.Error)
}

type pathManagerParent interface {
	logger.Writer
}

type pathManager struct {
	logLevel           conf.LogLevel
	rtspAddress        string
	dumpPackets        bool
	readTimeout        conf.Duration
	writeTimeout       conf.Duration
	writeQueueSize     int
	udpReadBufferSize  uint
	udpWriteBufferSize uint
	udpMaxPayloadSize  int
	rtspEncryption     conf.Encryption
	supportsIPv6       bool
	pathConfs          map[string]*conf.Path
	authManager        pathManagerAuthManager
	externalCmdPool    *externalcmd.Pool
	metrics            *metrics.Metrics
	parent             pathManagerParent

	ctx       context.Context
	ctxCancel func()
	wg        sync.WaitGroup
	hlsServer *hls.Server
	paths     map[string]*path

	// in
	chReloadConf          chan map[string]*conf.Path
	chSetHLSServer        chan pathSetHLSServerReq
	chRemovePath          chan *path
	chClosePathIfIdle     chan *path
	chSetPathAvailable    chan *path
	chSetPathNotAvailable chan *path
	chFindPathConf        chan defs.PathFindPathConfReq
	chDescribe            chan defs.PathDescribeReq
	chAddReader           chan defs.PathAddReaderReq
	chAddPublisher        chan defs.PathAddPublisherReq
	chAPIPathsList        chan pathAPIPathsListReq
	chAPIPathsGet         chan pathAPIPathsGetReq
	chAPIForwardDestsList chan pathAPIForwardDestsListReq
	chAPIForwardDestsGet  chan pathAPIForwardDestsGetReq
	chAPIStaticSourcesGet chan pathAPIStaticSourcesGetReq
}

func (pm *pathManager) initialize() {
	ctx, ctxCancel := context.WithCancel(context.Background())

	pm.ctx = ctx
	pm.ctxCancel = ctxCancel
	pm.paths = make(map[string]*path)
	pm.chReloadConf = make(chan map[string]*conf.Path)
	pm.chSetHLSServer = make(chan pathSetHLSServerReq)
	pm.chRemovePath = make(chan *path)
	pm.chClosePathIfIdle = make(chan *path)
	pm.chSetPathAvailable = make(chan *path)
	pm.chSetPathNotAvailable = make(chan *path)
	pm.chFindPathConf = make(chan defs.PathFindPathConfReq)
	pm.chDescribe = make(chan defs.PathDescribeReq)
	pm.chAddReader = make(chan defs.PathAddReaderReq)
	pm.chAddPublisher = make(chan defs.PathAddPublisherReq)
	pm.chAPIPathsList = make(chan pathAPIPathsListReq)
	pm.chAPIPathsGet = make(chan pathAPIPathsGetReq)
	pm.chAPIForwardDestsList = make(chan pathAPIForwardDestsListReq)
	pm.chAPIForwardDestsGet = make(chan pathAPIForwardDestsGetReq)
	pm.chAPIStaticSourcesGet = make(chan pathAPIStaticSourcesGetReq)

	for _, pathConf := range pm.pathConfs {
		if pathConf.Regexp == nil {
			pm.createPath(pathConf, pathConf.Name, nil)
		}
	}

	pm.Log(logger.Debug, "path manager created")

	pm.wg.Add(1)
	go pm.run()

	if pm.metrics != nil {
		pm.metrics.SetPathManager(pm)
	}
}

func (pm *pathManager) close() {
	pm.Log(logger.Debug, "path manager is shutting down")

	if pm.metrics != nil {
		pm.metrics.SetPathManager(nil)
	}

	pm.ctxCancel()
	pm.wg.Wait()
}

// Log implements logger.Writer.
func (pm *pathManager) Log(level logger.Level, format string, args ...any) {
	pm.parent.Log(level, format, args...)
}

func (pm *pathManager) run() {
	defer pm.wg.Done()

outer:
	for {
		select {
		case newPaths := <-pm.chReloadConf:
			pm.doReloadConf(newPaths)

		case req := <-pm.chSetHLSServer:
			pm.doSetHLSServer(req)

		case pa := <-pm.chRemovePath:
			if pa2, ok := pm.paths[pa.name]; ok && pa2 == pa {
				delete(pm.paths, pa.name)
			}

		case pa := <-pm.chClosePathIfIdle:
			if pa.pendingRequests.Load() == 0 {
				pm.doClosePath(pa)
			}

		case pa := <-pm.chSetPathAvailable:
			pm.doSetPathAvailable(pa)

		case pa := <-pm.chSetPathNotAvailable:
			pm.doSetPathNotAvailable(pa)

		case req := <-pm.chFindPathConf:
			pm.doFindPathConf(req)

		case req := <-pm.chDescribe:
			pm.doDescribe(req)

		case req := <-pm.chAddReader:
			pm.doAddReader(req)

		case req := <-pm.chAddPublisher:
			pm.doAddPublisher(req)

		case req := <-pm.chAPIPathsList:
			pm.doAPIPathsList(req)

		case req := <-pm.chAPIPathsGet:
			pm.doAPIPathsGet(req)

		case req := <-pm.chAPIForwardDestsList:
			pm.doAPIForwardDestsList(req)

		case req := <-pm.chAPIForwardDestsGet:
			pm.doAPIForwardDestsGet(req)

		case req := <-pm.chAPIStaticSourcesGet:
			pm.doAPIStaticSourcesGet(req)

		case <-pm.ctx.Done():
			break outer
		}
	}

	pm.ctxCancel()
}

func (pm *pathManager) doReloadConf(newPaths map[string]*conf.Path) {
	confsToRecreate := make(map[string]struct{})
	confsToReload := make(map[string]struct{})

	for confName, pathConf := range pm.pathConfs {
		if newPath, ok := newPaths[confName]; ok {
			if !newPath.Equal(pathConf) {
				if pathConfCanBeUpdated(pathConf, newPath) {
					confsToReload[confName] = struct{}{}
				} else {
					confsToRecreate[confName] = struct{}{}
				}
			}
		}
	}

	// process existing paths
	for pathName, pa := range pm.paths {
		newPathConf, _, err := conf.FindPathConf(newPaths, pathName)
		// path does not have a config anymore: delete it
		if err != nil {
			pm.doClosePath(pa)
			continue
		}

		// path now belongs to a different config
		if newPathConf.Name != pa.confName {
			// path config can be hot reloaded
			oldPathConf := pm.pathConfs[pa.confName]
			if pathConfCanBeUpdated(oldPathConf, newPathConf) {
				pa.confName = newPathConf.Name
				go pa.reloadConf(newPathConf)
				continue
			}

			// Configuration cannot be hot reloaded: delete the path
			pm.doClosePath(pa)
			continue
		}

		// path configuration has changed and cannot be hot reloaded: delete path
		if _, ok := confsToRecreate[newPathConf.Name]; ok {
			pm.doClosePath(pa)
			continue
		}

		// path configuration has changed but can be hot reloaded: reload it
		if _, ok := confsToReload[newPathConf.Name]; ok {
			go pa.reloadConf(newPathConf)
		}
	}

	pm.pathConfs = newPaths

	// create new static paths
	for pathConfName, pathConf := range newPaths {
		if pathConf.Regexp == nil {
			if _, ok := pm.paths[pathConfName]; !ok {
				pm.createPath(pathConf, pathConfName, nil)
			}
		}
	}
}

func (pm *pathManager) doClosePath(pa *path) {
	if pm.hlsServer != nil {
		pm.hlsServer.PathNotAvailable(pa)
	}

	delete(pm.paths, pa.name)
	pa.close()
	pa.wait() // avoid conflicts between sources
}

func (pm *pathManager) doSetHLSServer(req pathSetHLSServerReq) {
	pm.hlsServer = req.s

	req.res <- pathSetHLSServerRes{availablePaths: availablePaths(pm.paths)}
}

func (pm *pathManager) doSetPathAvailable(pa *path) {
	if pa2, ok := pm.paths[pa.name]; !ok || pa2 != pa {
		return
	}

	pm.paths[pa.name].available = true

	if pm.hlsServer != nil {
		pm.hlsServer.PathAvailable(pa)
	}
}

func (pm *pathManager) doSetPathNotAvailable(pa *path) {
	if pa2, ok := pm.paths[pa.name]; !ok || pa2 != pa {
		return
	}

	pm.paths[pa.name].available = false

	if pm.hlsServer != nil {
		pm.hlsServer.PathNotAvailable(pa)
	}
}

func (pm *pathManager) doFindPathConf(req defs.PathFindPathConfReq) {
	pathConf, _, err := conf.FindPathConf(pm.pathConfs, req.AccessRequest.Name)
	if err != nil {
		req.Res <- defs.PathFindPathConfRes{Err: err}
		return
	}

	result, err2 := pm.authManager.Authenticate(req.AccessRequest.ToAuthRequest())
	if err2 != nil {
		req.Res <- defs.PathFindPathConfRes{Err: err2}
		return
	}

	_, pathConf, _, err = pm.applyAuthPath(req.AccessRequest.Name, result, pathConf, nil)
	if err != nil {
		req.Res <- defs.PathFindPathConfRes{Err: err}
		return
	}

	req.Res <- defs.PathFindPathConfRes{
		Conf:    pathConf,
		AuthRes: result,
	}
}

func (pm *pathManager) doDescribe(req defs.PathDescribeReq) {
	pathConf, pathMatches, err := conf.FindPathConf(pm.pathConfs, req.AccessRequest.Name)
	if err != nil {
		req.Res <- defs.PathDescribeRes{Err: err}
		return
	}

	name := req.AccessRequest.Name

	if !req.AccessRequest.SkipAuth {
		result, err2 := pm.authManager.Authenticate(req.AccessRequest.ToAuthRequest())
		if err2 != nil {
			req.Res <- defs.PathDescribeRes{Err: err2}
			return
		}

		name, pathConf, pathMatches, err = pm.applyAuthPath(name, result, pathConf, pathMatches)
		if err != nil {
			req.Res <- defs.PathDescribeRes{Err: err}
			return
		}
	}

	// create path if it doesn't exist
	if _, ok := pm.paths[name]; !ok {
		pm.createPath(pathConf, name, pathMatches)
	}

	pa := pm.paths[name]

	pa.pendingRequests.Add(1)

	req.Res <- defs.PathDescribeRes{Path: pa}
}

func (pm *pathManager) doAddReader(req defs.PathAddReaderReq) {
	pathConf, pathMatches, err := conf.FindPathConf(pm.pathConfs, req.AccessRequest.Name)
	if err != nil {
		req.Res <- defs.PathAddReaderRes{Err: err}
		return
	}

	name := req.AccessRequest.Name
	result := &auth.Result{}

	if !req.AccessRequest.SkipAuth {
		var authErr *auth.Error
		result, authErr = pm.authManager.Authenticate(req.AccessRequest.ToAuthRequest())
		if authErr != nil {
			req.Res <- defs.PathAddReaderRes{Err: authErr}
			return
		}

		name, pathConf, pathMatches, err = pm.applyAuthPath(name, result, pathConf, pathMatches)
		if err != nil {
			req.Res <- defs.PathAddReaderRes{Err: err}
			return
		}
	}

	// create path if it doesn't exist
	if _, ok := pm.paths[name]; !ok {
		pm.createPath(pathConf, name, pathMatches)
	}

	pa := pm.paths[name]

	pa.pendingRequests.Add(1)

	req.Res <- defs.PathAddReaderRes{
		Path:    pa,
		AuthRes: result,
	}
}

func (pm *pathManager) doAddPublisher(req defs.PathAddPublisherReq) {
	pathConf, pathMatches, err := conf.FindPathConf(pm.pathConfs, req.AccessRequest.Name)
	if err != nil {
		req.Res <- defs.PathAddPublisherRes{Err: err}
		return
	}

	name := req.AccessRequest.Name
	result := &auth.Result{}

	if !req.AccessRequest.SkipAuth {
		var authErr *auth.Error
		result, authErr = pm.authManager.Authenticate(req.AccessRequest.ToAuthRequest())
		if authErr != nil {
			req.Res <- defs.PathAddPublisherRes{Err: authErr}
			return
		}

		name, pathConf, pathMatches, err = pm.applyAuthPath(name, result, pathConf, pathMatches)
		if err != nil {
			req.Res <- defs.PathAddPublisherRes{Err: err}
			return
		}
	}

	if req.ConfToMatch != nil && !pathConf.Equal(req.ConfToMatch) {
		req.Res <- defs.PathAddPublisherRes{Err: fmt.Errorf("configuration has changed")}
		return
	}

	// create path if it doesn't exist
	if _, ok := pm.paths[name]; !ok {
		pm.createPath(pathConf, name, pathMatches)
	}

	pa := pm.paths[name]

	pa.pendingRequests.Add(1)

	req.Res <- defs.PathAddPublisherRes{
		Path:    pa,
		AuthRes: result,
	}
}

// applyAuthPath returns the path name, configuration and matches the request must be routed to:
// the ones of the path returned by the authentication, if it overrides the requested path,
// otherwise the given ones.
func (pm *pathManager) applyAuthPath(
	name string,
	result *auth.Result,
	pathConf *conf.Path,
	pathMatches []string,
) (string, *conf.Path, []string, error) {
	if result.Path == "" || result.Path == name {
		return name, pathConf, pathMatches, nil
	}

	pathConf, pathMatches, err := conf.FindPathConf(pm.pathConfs, result.Path)
	if err != nil {
		return "", nil, nil, err
	}

	return result.Path, pathConf, pathMatches, nil
}

func (pm *pathManager) doAPIPathsList(req pathAPIPathsListReq) {
	paths := make(map[string]*path)
	maps.Copy(paths, pm.paths)

	req.res <- pathAPIPathsListRes{paths: paths}
}

func (pm *pathManager) doAPIPathsGet(req pathAPIPathsGetReq) {
	pa, ok := pm.paths[req.name]
	if !ok {
		req.res <- pathAPIPathsGetRes{err: conf.ErrPathNotFound}
		return
	}

	req.res <- pathAPIPathsGetRes{path: pa}
}

func (pm *pathManager) doAPIForwardDestsList(req pathAPIForwardDestsListReq) {
	pa, ok := pm.paths[req.name]
	if !ok {
		req.res <- pathAPIForwardDestsListRes{err: conf.ErrPathNotFound}
		return
	}

	req.res <- pathAPIForwardDestsListRes{path: pa}
}

func (pm *pathManager) doAPIForwardDestsGet(req pathAPIForwardDestsGetReq) {
	pa, ok := pm.paths[req.name]
	if !ok {
		req.res <- pathAPIForwardDestsGetRes{err: conf.ErrPathNotFound}
		return
	}

	req.res <- pathAPIForwardDestsGetRes{path: pa}
}

func (pm *pathManager) doAPIStaticSourcesGet(req pathAPIStaticSourcesGetReq) {
	pa, ok := pm.paths[req.name]
	if !ok {
		req.res <- pathAPIStaticSourcesGetRes{err: conf.ErrPathNotFound}
		return
	}

	req.res <- pathAPIStaticSourcesGetRes{path: pa}
}

func (pm *pathManager) createPath(
	pathConf *conf.Path,
	name string,
	matches []string,
) {
	pa := &path{
		parentCtx:          pm.ctx,
		logLevel:           pm.logLevel,
		dumpPackets:        pm.dumpPackets,
		rtspAddress:        pm.rtspAddress,
		readTimeout:        pm.readTimeout,
		writeTimeout:       pm.writeTimeout,
		writeQueueSize:     pm.writeQueueSize,
		udpReadBufferSize:  pm.udpReadBufferSize,
		udpWriteBufferSize: pm.udpWriteBufferSize,
		udpMaxPayloadSize:  pm.udpMaxPayloadSize,
		rtspEncryption:     pm.rtspEncryption,
		supportsIPv6:       pm.supportsIPv6,
		conf:               pathConf,
		name:               name,
		matches:            matches,
		wg:                 &pm.wg,
		externalCmdPool:    pm.externalCmdPool,
		parent:             pm,
	}
	pa.initialize()
	pm.paths[name] = pa
}

// ReloadPathConfs is called by core.
func (pm *pathManager) ReloadPathConfs(pathConfs map[string]*conf.Path) {
	select {
	case pm.chReloadConf <- pathConfs:
	case <-pm.ctx.Done():
	}
}

// setPathAvailable is called by path.
func (pm *pathManager) setPathAvailable(pa *path) {
	select {
	case pm.chSetPathAvailable <- pa:
	case <-pm.ctx.Done():
	case <-pa.ctx.Done(): // in case pathManager is blocked by path.wait()
	}
}

// setPathNotAvailable is called by path.
func (pm *pathManager) setPathNotAvailable(pa *path) {
	select {
	case pm.chSetPathNotAvailable <- pa:
	case <-pm.ctx.Done():
	case <-pa.ctx.Done(): // in case pathManager is blocked by path.wait()
	}
}

// removePath is called by path.
func (pm *pathManager) removePath(pa *path) {
	select {
	case pm.chRemovePath <- pa:
	case <-pm.ctx.Done():
	case <-pa.ctx.Done(): // in case pathManager is blocked by path.wait()
	}
}

// closePath is called by path.
func (pm *pathManager) closePathIfIdle(pa *path) {
	select {
	case pm.chClosePathIfIdle <- pa:
	case <-pm.ctx.Done():
	case <-pa.ctx.Done(): // in case pathManager is blocked by path.wait()
	}
}

// FindPathConf is called by a reader or publisher.
func (pm *pathManager) FindPathConf(req defs.PathFindPathConfReq) (*defs.PathFindPathConfRes, error) {
	req.Res = make(chan defs.PathFindPathConfRes)
	select {
	case pm.chFindPathConf <- req:
		res := <-req.Res
		if res.Err != nil {
			if terr, ok := errors.AsType[*auth.Error](res.Err); ok && !terr.AskCredentials {
				auth.LogAndDelayError(req.Author, terr)
			}
			return nil, res.Err
		}

		return &res, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// Describe is called by a reader or publisher.
func (pm *pathManager) Describe(req defs.PathDescribeReq) (*defs.PathDescribeRes, error) {
	req.Res = make(chan defs.PathDescribeRes)
	select {
	case pm.chDescribe <- req:
		res1 := <-req.Res
		if res1.Err != nil {
			if terr, ok := errors.AsType[*auth.Error](res1.Err); ok && !terr.AskCredentials {
				auth.LogAndDelayError(req.Author, terr)
			}
			return nil, res1.Err
		}

		res2, err := res1.Path.(*path).describe(req)
		if err != nil {
			return nil, err
		}

		res2.Path = res1.Path
		return res2, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// AddPublisher is called by a publisher.
func (pm *pathManager) AddPublisher(req defs.PathAddPublisherReq) (*defs.PathAddPublisherRes, error) {
	req.Res = make(chan defs.PathAddPublisherRes)
	select {
	case pm.chAddPublisher <- req:
		res1 := <-req.Res
		if res1.Err != nil {
			if terr, ok := errors.AsType[*auth.Error](res1.Err); ok && !terr.AskCredentials {
				auth.LogAndDelayError(req.Author, terr)
			}
			return nil, res1.Err
		}

		res2, err := res1.Path.(*path).addPublisher(req)
		if err != nil {
			return nil, err
		}

		res2.Path = res1.Path
		res2.AuthRes = res1.AuthRes

		return res2, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// AddReader is called by a reader.
func (pm *pathManager) AddReader(req defs.PathAddReaderReq) (*defs.PathAddReaderRes, error) {
	req.Res = make(chan defs.PathAddReaderRes)
	select {
	case pm.chAddReader <- req:
		res1 := <-req.Res
		if res1.Err != nil {
			if terr, ok := errors.AsType[*auth.Error](res1.Err); ok && !terr.AskCredentials {
				auth.LogAndDelayError(req.Author, terr)
			}
			return nil, res1.Err
		}

		res2, err := res1.Path.(*path).addReader(req)
		if err != nil {
			return nil, err
		}

		res2.Path = res1.Path
		res2.AuthRes = res1.AuthRes

		return res2, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// SetHLSServer is called by hls.Server.
func (pm *pathManager) SetHLSServer(s *hls.Server) []defs.Path {
	req := pathSetHLSServerReq{
		s:   s,
		res: make(chan pathSetHLSServerRes),
	}

	select {
	case pm.chSetHLSServer <- req:
		res := <-req.res
		return res.availablePaths

	case <-pm.ctx.Done():
		return nil
	}
}

// APIPathsList implements defs.APIPathManager.
func (pm *pathManager) APIPathsList() (*defs.APIPathList, error) {
	req := pathAPIPathsListReq{
		res: make(chan pathAPIPathsListRes),
	}

	select {
	case pm.chAPIPathsList <- req:
		res := <-req.res

		res.data = &defs.APIPathList{
			Items: []defs.APIPath{},
		}

		for _, pa := range res.paths {
			item, err := pa.APIPathsGet(pathAPIPathsGetReq{})
			if err == nil {
				res.data.Items = append(res.data.Items, *item)
			}
		}

		sort.Slice(res.data.Items, func(i, j int) bool {
			return res.data.Items[i].Name < res.data.Items[j].Name
		})

		return res.data, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APIPathsGet implements defs.APIPathManager.
func (pm *pathManager) APIPathsGet(name string) (*defs.APIPath, error) {
	req := pathAPIPathsGetReq{
		name: name,
		res:  make(chan pathAPIPathsGetRes),
	}

	select {
	case pm.chAPIPathsGet <- req:
		res := <-req.res
		if res.err != nil {
			return nil, res.err
		}

		data, err := res.path.APIPathsGet(req)
		return data, err

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APIReadersList implements defs.APIPathManager.
func (pm *pathManager) APIReadersList(name string) (*defs.APIPathReaderList, error) {
	readers, err := pm.apiPathReaders(name)
	if err != nil {
		return nil, err
	}

	return &defs.APIPathReaderList{Items: readers}, nil
}

// APIReadersGet implements defs.APIPathManager.
func (pm *pathManager) APIReadersGet(name string, id string) (*defs.APIPathReader, error) {
	readers, err := pm.apiPathReaders(name)
	if err != nil {
		return nil, err
	}

	for _, r := range readers {
		if r.ID == id {
			return &r, nil
		}
	}

	return nil, defs.ErrPathReaderNotFound
}

func (pm *pathManager) apiPathReaders(name string) ([]defs.APIPathReader, error) {
	req := pathAPIPathsGetReq{
		name: name,
		res:  make(chan pathAPIPathsGetRes),
	}

	select {
	case pm.chAPIPathsGet <- req:
		res := <-req.res
		if res.err != nil {
			return nil, res.err
		}

		return res.path.APIReadersList()

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APIForwardDestsList implements defs.APIPathManager.
func (pm *pathManager) APIForwardDestsList(name string) (*defs.APIForwardDestList, error) {
	req := pathAPIForwardDestsListReq{
		name: name,
		res:  make(chan pathAPIForwardDestsListRes),
	}

	select {
	case pm.chAPIForwardDestsList <- req:
		res := <-req.res
		if res.err != nil {
			return nil, res.err
		}

		data := res.path.APIForwardDestsList()
		return data, nil

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APIForwardDestsGet implements defs.APIPathManager.
func (pm *pathManager) APIForwardDestsGet(name string, id uuid.UUID) (*defs.APIForwardDest, error) {
	req := pathAPIForwardDestsGetReq{
		name: name,
		id:   id,
		res:  make(chan pathAPIForwardDestsGetRes),
	}

	select {
	case pm.chAPIForwardDestsGet <- req:
		res := <-req.res
		if res.err != nil {
			return nil, res.err
		}

		data, err := res.path.APIForwardDestsGet(req.id)
		return data, err

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}

// APIStaticSourcesGet implements defs.APIPathManager.
func (pm *pathManager) APIStaticSourcesGet(name string) (*defs.APIStaticSource, error) {
	req := pathAPIStaticSourcesGetReq{
		name: name,
		res:  make(chan pathAPIStaticSourcesGetRes),
	}

	select {
	case pm.chAPIStaticSourcesGet <- req:
		res := <-req.res
		if res.err != nil {
			return nil, res.err
		}

		data, err := res.path.APIStaticSourcesGet(req)
		return data, err

	case <-pm.ctx.Done():
		return nil, fmt.Errorf("terminated")
	}
}
