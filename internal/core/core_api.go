package core

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/logger"
)

func newInternalUserIDs(count int) []uuid.UUID {
	ids := make([]uuid.UUID, count)
	for i := range ids {
		ids[i] = uuid.New()
	}
	return ids
}

func internalUserIndex(ids []uuid.UUID, id uuid.UUID) int {
	for i, existing := range ids {
		if existing == id {
			return i
		}
	}
	return -1
}

func cloneIPNetworks(networks []conf.IPNetwork) []conf.IPNetwork {
	cloned := slices.Clone(networks)
	for i := range cloned {
		cloned[i].IP = slices.Clone(cloned[i].IP)
		cloned[i].Mask = slices.Clone(cloned[i].Mask)
	}
	return cloned
}

type configGlobalPatchReq struct {
	conf conf.OptionalGlobal
	res  chan error
}

type configPathDefaultsPatchReq struct {
	conf conf.OptionalPath
	res  chan error
}

type configPathAddReq struct {
	name string
	conf conf.OptionalPath
	res  chan error
}

type configPathPatchReq struct {
	name string
	conf conf.OptionalPath
	res  chan error
}

type configPathReplaceReq struct {
	name string
	conf conf.OptionalPath
	res  chan error
}

type configPathDeleteReq struct {
	name string
	res  chan error
}

type configInternalUserRes struct {
	id  uuid.UUID
	err error
}

type configInternalUserReq struct {
	id       uuid.UUID
	user     conf.AuthInternalUser
	optional conf.OptionalAuthInternalUser
	res      chan configInternalUserRes
}

func (p *Core) apiConfigSnapshot() *conf.Conf {
	p.confMutex.RLock()
	defer p.confMutex.RUnlock()
	return p.conf
}

func (p *Core) doAPIConfigGlobalPatch(in conf.OptionalGlobal) (*conf.Conf, error) {
	if err := restoreRedactedGlobalValues(in.Values, p.conf); err != nil {
		return nil, err
	}

	newConf := p.conf.Clone()

	err := newConf.PatchGlobal(&in)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

func (p *Core) doAPIConfigPathDefaultsPatch(in conf.OptionalPath) (*conf.Conf, error) {
	restoreRedactedPathValues(in.Values, &p.conf.PathDefaults)

	newConf := p.conf.Clone()

	err := newConf.PatchPathDefaults(&in)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

func (p *Core) doAPIConfigPathAdd(name string, in conf.OptionalPath) (*conf.Conf, error) {
	newConf := p.conf.Clone()

	err := newConf.AddPath(name, &in)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

func (p *Core) doAPIConfigPathPatch(name string, in conf.OptionalPath) (*conf.Conf, error) {
	if old, ok := p.conf.Paths[name]; ok {
		restoreRedactedPathValues(in.Values, old)
	}

	newConf := p.conf.Clone()

	err := newConf.PatchPath(name, &in)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

func (p *Core) doAPIConfigPathReplace(name string, in conf.OptionalPath) (*conf.Conf, error) {
	if old, ok := p.conf.Paths[name]; ok {
		restoreRedactedPathValues(in.Values, old)
	}

	newConf := p.conf.Clone()

	err := newConf.ReplacePath(name, &in)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

func (p *Core) doAPIConfigPathDelete(name string) (*conf.Conf, error) {
	newConf := p.conf.Clone()

	err := newConf.RemovePath(name)
	if err != nil {
		return nil, err
	}

	p.Log(logger.Info, "reloading configuration (API request)")
	return newConf, nil
}

// APIConfigUnredactedSnapshot implements apiParent.
func (p *Core) APIConfigUnredactedSnapshot() *conf.Conf {
	return p.apiConfigSnapshot()
}

// APIConfigRedactedSnapshot implements apiParent.
// Only the fields served by the configuration endpoints are redacted.
func (p *Core) APIConfigRedactedSnapshot() *conf.Conf {
	return redactConfig(p.apiConfigSnapshot())
}

// APIConfigGlobalPatch implements apiParent.
func (p *Core) APIConfigGlobalPatch(reqCtx context.Context, in conf.OptionalGlobal) error {
	res := make(chan error)
	select {
	case p.chAPIConfigGlobalPatch <- configGlobalPatchReq{conf: in, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigPathDefaultsPatch implements apiParent.
func (p *Core) APIConfigPathDefaultsPatch(reqCtx context.Context, in conf.OptionalPath) error {
	res := make(chan error)
	select {
	case p.chAPIConfigPathDefaultsPatch <- configPathDefaultsPatchReq{conf: in, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigPathsAdd implements apiParent.
func (p *Core) APIConfigPathsAdd(reqCtx context.Context, name string, in conf.OptionalPath) error {
	res := make(chan error)
	select {
	case p.chAPIConfigPathAdd <- configPathAddReq{name: name, conf: in, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigPathsPatch implements apiParent.
func (p *Core) APIConfigPathsPatch(reqCtx context.Context, name string, in conf.OptionalPath) error {
	res := make(chan error)
	select {
	case p.chAPIConfigPathPatch <- configPathPatchReq{name: name, conf: in, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigPathsReplace implements apiParent.
func (p *Core) APIConfigPathsReplace(reqCtx context.Context, name string, in conf.OptionalPath) error {
	res := make(chan error)
	select {
	case p.chAPIConfigPathReplace <- configPathReplaceReq{name: name, conf: in, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigPathsDelete implements apiParent.
func (p *Core) APIConfigPathsDelete(reqCtx context.Context, name string) error {
	res := make(chan error)
	select {
	case p.chAPIConfigPathDelete <- configPathDeleteReq{name: name, res: res}:
		return <-res
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigInternalUsersSnapshot implements apiParent.
func (p *Core) APIConfigInternalUsersSnapshot() ([]defs.APIInternalUser, error) {
	p.confMutex.RLock()
	c, ids := p.conf, p.internalUserIDs
	p.confMutex.RUnlock()

	if c.HasDeprecatedCredentials {
		return nil, conf.ErrAuthInternalUserDeprecatedCredentials
	}

	items := make([]defs.APIInternalUser, len(c.AuthInternalUsers))
	for i, user := range c.AuthInternalUsers {
		items[i] = defs.APIInternalUser{
			ID:            ids[i],
			Pos:           i + 1,
			User:          user.User,
			Pass:          redactSecretCredential(user.Pass),
			IPs:           cloneIPNetworks(user.IPs),
			SRTPassphrase: redactSecretString(user.SRTPassphrase),
			Permissions:   slices.Clone(user.Permissions),
		}
	}
	return items, nil
}

func (p *Core) doAPIConfigInternalUserAdd(req configInternalUserReq) (*conf.Conf, []uuid.UUID, uuid.UUID, error) {
	newConf := p.conf.Clone()
	newIDs := append([]uuid.UUID(nil), p.internalUserIDs...)

	err := newConf.AddInternalUser(&req.user)
	if err != nil {
		return nil, nil, uuid.Nil, err
	}

	id := uuid.New()
	newIDs = append(newIDs, id)

	return newConf, newIDs, id, nil
}

func (p *Core) doAPIConfigInternalUserPatch(req configInternalUserReq) (*conf.Conf, []uuid.UUID, uuid.UUID, error) {
	newConf := p.conf.Clone()
	newIDs := append([]uuid.UUID(nil), p.internalUserIDs...)

	index := internalUserIndex(newIDs, req.id)
	if index < 0 {
		return nil, nil, uuid.Nil, conf.ErrAuthInternalUserNotFound
	}

	if req.optional.Pass != nil {
		pass := restoreSecret(*req.optional.Pass, p.conf.AuthInternalUsers[index].Pass)
		req.optional.Pass = &pass
	}
	if req.optional.SRTPassphrase != nil {
		passphrase := restoreSecret(*req.optional.SRTPassphrase, p.conf.AuthInternalUsers[index].SRTPassphrase)
		req.optional.SRTPassphrase = &passphrase
	}

	err := newConf.PatchInternalUser(index, &req.optional)
	if err != nil {
		return nil, nil, uuid.Nil, err
	}

	return newConf, newIDs, req.id, nil
}

func (p *Core) doAPIConfigInternalUserReplace(req configInternalUserReq) (*conf.Conf, []uuid.UUID, uuid.UUID, error) {
	newConf := p.conf.Clone()
	newIDs := append([]uuid.UUID(nil), p.internalUserIDs...)

	index := internalUserIndex(newIDs, req.id)
	if index < 0 {
		return nil, nil, uuid.Nil, conf.ErrAuthInternalUserNotFound
	}

	req.user.Pass = restoreSecret(req.user.Pass, p.conf.AuthInternalUsers[index].Pass)
	req.user.SRTPassphrase = restoreSecret(req.user.SRTPassphrase, p.conf.AuthInternalUsers[index].SRTPassphrase)

	err := newConf.ReplaceInternalUser(index, &req.user)
	if err != nil {
		return nil, nil, uuid.Nil, err
	}

	return newConf, newIDs, req.id, nil
}

func (p *Core) doAPIConfigInternalUserDelete(req configInternalUserReq) (*conf.Conf, []uuid.UUID, uuid.UUID, error) {
	newConf := p.conf.Clone()
	newIDs := append([]uuid.UUID(nil), p.internalUserIDs...)

	index := internalUserIndex(newIDs, req.id)
	if index < 0 {
		return nil, nil, uuid.Nil, conf.ErrAuthInternalUserNotFound
	}

	err := newConf.DeleteInternalUser(index)
	if err != nil {
		return nil, nil, uuid.Nil, err
	}

	newIDs = append(newIDs[:index], newIDs[index+1:]...)

	return newConf, newIDs, req.id, nil
}

// APIConfigInternalUsersAdd implements apiParent.
func (p *Core) APIConfigInternalUsersAdd(reqCtx context.Context, user conf.AuthInternalUser) (uuid.UUID, error) {
	req := configInternalUserReq{
		user: user,
		res:  make(chan configInternalUserRes),
	}

	select {
	case p.chAPIConfigInternalUserAdd <- req:
		res := <-req.res
		return res.id, res.err
	case <-p.ctx.Done():
		return uuid.Nil, fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return uuid.Nil, reqCtx.Err()
	}
}

// APIConfigInternalUsersPatch implements apiParent.
func (p *Core) APIConfigInternalUsersPatch(
	reqCtx context.Context,
	id uuid.UUID,
	optional conf.OptionalAuthInternalUser,
) error {
	req := configInternalUserReq{
		id:       id,
		optional: optional,
		res:      make(chan configInternalUserRes),
	}

	select {
	case p.chAPIConfigInternalUserPatch <- req:
		res := <-req.res
		return res.err
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigInternalUsersReplace implements apiParent.
func (p *Core) APIConfigInternalUsersReplace(reqCtx context.Context, id uuid.UUID, user conf.AuthInternalUser) error {
	req := configInternalUserReq{
		id:   id,
		user: user,
		res:  make(chan configInternalUserRes),
	}

	select {
	case p.chAPIConfigInternalUserReplace <- req:
		res := <-req.res
		return res.err
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}

// APIConfigInternalUsersDelete implements apiParent.
func (p *Core) APIConfigInternalUsersDelete(reqCtx context.Context, id uuid.UUID) error {
	req := configInternalUserReq{
		id:  id,
		res: make(chan configInternalUserRes),
	}

	select {
	case p.chAPIConfigInternalUserDelete <- req:
		res := <-req.res
		return res.err
	case <-p.ctx.Done():
		return fmt.Errorf("terminated")
	case <-reqCtx.Done():
		return reqCtx.Err()
	}
}
