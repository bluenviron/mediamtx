//nolint:dupl
package api //nolint:revive

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/defs"
	"github.com/bluenviron/mediamtx/internal/recordstore"
)

func (a *API) onPathsList(ctx *gin.Context) {
	includeRecordings, err := strconv.ParseBool(ctx.DefaultQuery("includeRecordings", "false"))
	if err != nil {
		a.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid 'includeRecordings' parameter: %w", err))
		return
	}

	data, err := a.PathManager.APIPathsList(ctx.Request.Context())
	if err != nil {
		a.writeError(ctx, http.StatusInternalServerError, err)
		return
	}

	if includeRecordings {
		pathConfs := a.Parent.APIConfigUnredactedSnapshot().Paths

		runtimeNames := make(map[string]struct{}, len(data.Items))
		for _, item := range data.Items {
			runtimeNames[item.Name] = struct{}{}
		}

		var pathNames []string
		pathNames, err = recordstore.FindAllPathsWithSegments(ctx.Request.Context(), pathConfs)
		if err != nil {
			return
		}

		for _, name := range pathNames {
			if _, ok := runtimeNames[name]; !ok {
				pathConf, _, _ := conf.FindPathConf(pathConfs, name)
				data.Items = append(data.Items, defs.APIPath{
					Name:     name,
					ConfName: pathConf.Name,
					Tracks:   []defs.APIPathTrackCodec{},
					Tracks2:  []defs.APIPathTrack{},
					Readers:  []defs.APIPathReader{},
				})
			}
		}

		sort.Slice(data.Items, func(i, j int) bool { return data.Items[i].Name < data.Items[j].Name })
	}

	data.Items = search(data.Items, ctx.Query("search"), func(p defs.APIPath) string { return p.Name })

	data.ItemCount = len(data.Items)
	pageCount, err := paginate(&data.Items, ctx.Query("itemsPerPage"), ctx.Query("page"))
	if err != nil {
		a.writeError(ctx, http.StatusBadRequest, err)
		return
	}
	data.PageCount = pageCount

	ctx.JSON(http.StatusOK, data)
}

func (a *API) onPathsGet(ctx *gin.Context) {
	pathName, ok := paramName(ctx)
	if !ok {
		a.writeError(ctx, http.StatusBadRequest, fmt.Errorf("invalid name"))
		return
	}

	data, err := a.PathManager.APIPathsGet(ctx.Request.Context(), pathName)
	if err != nil {
		// fall back to a recording
		if errors.Is(err, conf.ErrPathNotFound) {
			if conf.IsValidPathName(pathName) != nil {
				a.writeError(ctx, http.StatusNotFound, conf.ErrPathNotFound)
				return
			}

			pathConfs := a.Parent.APIConfigUnredactedSnapshot().Paths
			pathConf, _, confErr := conf.FindPathConf(pathConfs, pathName)
			if confErr != nil {
				a.writeError(ctx, http.StatusNotFound, conf.ErrPathNotFound)
				return
			}

			var found bool
			found, err = recordstore.PathHasSegments(ctx.Request.Context(), pathConf, pathName)
			if err != nil {
				a.writeError(ctx, http.StatusInternalServerError, err)
				return
			}
			if !found {
				a.writeError(ctx, http.StatusNotFound, conf.ErrPathNotFound)
				return
			}

			ctx.JSON(http.StatusOK, &defs.APIPath{
				Name:     pathName,
				ConfName: pathConf.Name,
				Tracks:   []defs.APIPathTrackCodec{},
				Tracks2:  []defs.APIPathTrack{},
				Readers:  []defs.APIPathReader{},
			})
			return
		}

		a.writeError(ctx, http.StatusInternalServerError, err)
		return
	}

	ctx.JSON(http.StatusOK, data)
}
