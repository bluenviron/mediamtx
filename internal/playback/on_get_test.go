package playback_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	amp4 "github.com/abema/go-mp4"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	mcodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/seekablebuffer"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf"
	"github.com/bluenviron/mediamtx/internal/playback"
	"github.com/bluenviron/mediamtx/internal/recordstore"
	"github.com/bluenviron/mediamtx/internal/test"
)

func writeSegment1(t *testing.T, fpath string) {
	t.Helper()

	init := fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
			{
				ID:        2,
				TimeScale: 48000,
				Codec: &mcodecs.MPEG4Audio{
					Config: mpeg4audio.AudioSpecificConfig{
						Type:          mpeg4audio.ObjectTypeAACLC,
						SampleRate:    48000,
						ChannelConfig: 2,
					},
				},
			},
		},
	}

	var buf1 seekablebuffer.Buffer
	err := init.Marshal(&buf1)
	require.NoError(t, err)

	var buf2 seekablebuffer.Buffer
	parts := fmp4.Parts{
		{
			Tracks: []*fmp4.PartTrack{
				{
					ID:       1,
					BaseTime: 30 * 90000,
					Samples: []*fmp4.Sample{
						{
							Duration: 30 * 90000,
							Payload:  []byte{1, 2},
						},
						{
							Duration:  1 * 90000,
							PTSOffset: 90000,
							Payload:   []byte{3, 4},
						},
						{
							Duration:        1 * 90000,
							PTSOffset:       -90000,
							IsNonSyncSample: true,
							Payload:         []byte{5, 6},
						}, // 62 secs
					},
				},
				{
					ID:       2,
					BaseTime: 31 * 48000,
					Samples: []*fmp4.Sample{
						{
							Duration: 29 * 48000,
							Payload:  []byte{1, 2},
						},
						{
							Duration: 1 * 48000,
							Payload:  []byte{3, 4},
						}, // 61 secs
					},
				},
			},
		},
	}
	err = parts.Marshal(&buf2)
	require.NoError(t, err)

	err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
	require.NoError(t, err)
}

func writeSegment2(t *testing.T, fpath string) {
	t.Helper()

	init := fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
			{
				ID:        2,
				TimeScale: 48000,
				Codec: &mcodecs.MPEG4Audio{
					Config: mpeg4audio.AudioSpecificConfig{
						Type:          mpeg4audio.ObjectTypeAACLC,
						SampleRate:    48000,
						ChannelConfig: 2,
					},
				},
			},
		},
	}

	var buf1 seekablebuffer.Buffer
	err := init.Marshal(&buf1)
	require.NoError(t, err)

	var buf2 seekablebuffer.Buffer
	parts := fmp4.Parts{ //nolint:dupl
		{
			Tracks: []*fmp4.PartTrack{{
				ID:       1,
				BaseTime: 0,
				Samples: []*fmp4.Sample{
					{
						Duration: 1 * 90000,
						Payload:  []byte{7, 8},
					}, // 1 sec
				},
			}},
		},
		{
			Tracks: []*fmp4.PartTrack{{
				ID:       2,
				BaseTime: 0,
				Samples: []*fmp4.Sample{
					{
						Duration: 1 * 48000,
						Payload:  []byte{5, 6},
					},
					{
						Duration: 1 * 48000,
						Payload:  []byte{7, 8},
					}, // 2 secs
				},
			}},
		},
		{
			SequenceNumber: 5,
			Tracks: []*fmp4.PartTrack{{
				ID:       1,
				BaseTime: 1 * 90000,
				Samples: []*fmp4.Sample{
					{
						Duration: 1 * 90000,
						Payload:  []byte{9, 10},
					},
					{
						Duration: 1 * 90000,
						Payload:  []byte{11, 12},
					},
					{
						Duration: 1 * 90000,
						Payload:  []byte{13, 14},
					}, // 4 secs
				},
			}},
		},
	}
	err = parts.Marshal(&buf2)
	require.NoError(t, err)

	err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
	require.NoError(t, err)
}

func writeSegment3(t *testing.T, fpath string) {
	t.Helper()

	init := fmp4.Init{
		Tracks: []*fmp4.InitTrack{
			{
				ID:        1,
				TimeScale: 90000,
				Codec: &mcodecs.H264{
					SPS: test.FormatH264.SPS,
					PPS: test.FormatH264.PPS,
				},
			},
		},
	}

	var buf1 seekablebuffer.Buffer
	err := init.Marshal(&buf1)
	require.NoError(t, err)

	var buf2 seekablebuffer.Buffer
	parts := fmp4.Parts{
		{
			Tracks: []*fmp4.PartTrack{{
				ID:       1,
				BaseTime: 0,
				Samples: []*fmp4.Sample{
					{
						Duration: 1 * 90000,
						Payload:  []byte{13, 14},
					},
				},
			}},
		},
	}
	err = parts.Marshal(&buf2)
	require.NoError(t, err)

	err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
	require.NoError(t, err)
}

func TestOnGet(t *testing.T) {
	for _, format := range []string{
		"fmp4",
		"mp4",
	} {
		for _, mode := range []string{
			"no_mtxi",
			"mtxi",
		} {
			t.Run(format+"_"+mode, func(t *testing.T) {
				dir := t.TempDir()

				err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
				require.NoError(t, err)

				init := fmp4.Init{
					Tracks: []*fmp4.InitTrack{
						{
							ID:        1,
							TimeScale: 90000,
							Codec: &mcodecs.H264{
								SPS: test.FormatH264.SPS,
								PPS: test.FormatH264.PPS,
							},
						},
						{
							ID:        2,
							TimeScale: 48000,
							Codec: &mcodecs.MPEG4Audio{
								Config: mpeg4audio.AudioSpecificConfig{
									Type:          mpeg4audio.ObjectTypeAACLC,
									SampleRate:    48000,
									ChannelConfig: 2,
								},
							},
						},
					},
				}

				// segment 1
				func() {
					if mode == "mtxi" {
						init.UserData = []amp4.IBox{&recordstore.Mtxi{
							StreamID:      uuid.MustParse("31564107-9e7e-4923-bf2f-631371a35397"),
							SegmentNumber: 4,
							DTS:           int64(11 * time.Second),
						}}
					}

					var buf1 seekablebuffer.Buffer
					err = init.Marshal(&buf1)
					require.NoError(t, err)

					var buf2 seekablebuffer.Buffer
					parts := fmp4.Parts{
						{
							Tracks: []*fmp4.PartTrack{
								{
									ID:       1,
									BaseTime: 30 * 90000,
									Samples: []*fmp4.Sample{
										{
											Duration: 30 * 90000,
											Payload:  []byte{1, 2},
										},
										{
											Duration:  1 * 90000,
											PTSOffset: 90000,
											Payload:   []byte{3, 4},
										},
										{
											Duration:        1 * 90000,
											PTSOffset:       -90000,
											IsNonSyncSample: true,
											Payload:         []byte{5, 6},
										}, // 62 secs
									},
								},
								{
									ID:       2,
									BaseTime: 31 * 48000,
									Samples: []*fmp4.Sample{
										{
											Duration: 29 * 48000,
											Payload:  []byte{1, 2},
										},
										{
											Duration: 1 * 48000,
											Payload:  []byte{3, 4},
										}, // 61 secs
									},
								},
							},
						},
					}
					err = parts.Marshal(&buf2)
					require.NoError(t, err)

					err = os.WriteFile(filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"),
						append(buf1.Bytes(), buf2.Bytes()...), 0o644)
					require.NoError(t, err)
				}()

				// segment 2
				func() { //nolint:dupl
					if mode == "mtxi" {
						init.UserData = []amp4.IBox{&recordstore.Mtxi{
							StreamID:      uuid.MustParse("31564107-9e7e-4923-bf2f-631371a35397"),
							SegmentNumber: 5,
							DTS:           int64(73 * time.Second),
						}}
					}

					var buf1 seekablebuffer.Buffer
					err = init.Marshal(&buf1)
					require.NoError(t, err)

					var buf2 seekablebuffer.Buffer
					parts := fmp4.Parts{ //nolint:dupl
						{
							Tracks: []*fmp4.PartTrack{{
								ID:       1,
								BaseTime: 0,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 90000,
										Payload:  []byte{7, 8},
									}, // 1 sec
								},
							}},
						},
						{
							Tracks: []*fmp4.PartTrack{{
								ID:       2,
								BaseTime: 0,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 48000,
										Payload:  []byte{5, 6},
									},
									{
										Duration: 1 * 48000,
										Payload:  []byte{7, 8},
									}, // 2 secs
								},
							}},
						},
						{
							SequenceNumber: 5,
							Tracks: []*fmp4.PartTrack{{
								ID:       1,
								BaseTime: 1 * 90000,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 90000,
										Payload:  []byte{9, 10},
									},
									{
										Duration: 1 * 90000,
										Payload:  []byte{11, 12},
									},
									{
										Duration: 1 * 90000,
										Payload:  []byte{13, 14},
									}, // 4 secs
								},
							}},
						},
					}
					err = parts.Marshal(&buf2)
					require.NoError(t, err)

					err = os.WriteFile(filepath.Join(dir, "mypath", "2008-11-07_11-23-02-500000.mp4"),
						append(buf1.Bytes(), buf2.Bytes()...), 0o644)
					require.NoError(t, err)
				}()

				// segment 3
				func() { //nolint:dupl
					if mode == "mtxi" {
						init.UserData = []amp4.IBox{&recordstore.Mtxi{
							StreamID:      uuid.MustParse("31564107-9e7e-4923-bf2f-631371a35397"),
							SegmentNumber: 6,
							DTS:           int64(75 * time.Second),
						}}
					}

					var buf1 seekablebuffer.Buffer
					err = init.Marshal(&buf1)
					require.NoError(t, err)

					var buf2 seekablebuffer.Buffer
					parts := fmp4.Parts{ //nolint:dupl
						{
							Tracks: []*fmp4.PartTrack{{
								ID:       1,
								BaseTime: 0,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 90000,
										Payload:  []byte{7, 8},
									}, // 1 sec
								},
							}},
						},
						{
							Tracks: []*fmp4.PartTrack{{
								ID:       2,
								BaseTime: 0,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 48000,
										Payload:  []byte{5, 6},
									},
									{
										Duration: 1 * 48000,
										Payload:  []byte{7, 8},
									}, // 2 secs
								},
							}},
						},
						{
							SequenceNumber: 5,
							Tracks: []*fmp4.PartTrack{{
								ID:       1,
								BaseTime: 1 * 90000,
								Samples: []*fmp4.Sample{
									{
										Duration: 1 * 90000,
										Payload:  []byte{9, 10},
									},
									{
										Duration: 1 * 90000,
										Payload:  []byte{11, 12},
									},
									{
										Duration: 1 * 90000,
										Payload:  []byte{13, 14},
									}, // 4 secs
								},
							}},
						},
					}
					err = parts.Marshal(&buf2)
					require.NoError(t, err)

					err = os.WriteFile(filepath.Join(dir, "mypath", "2008-11-07_11-23-04-500000.mp4"),
						append(buf1.Bytes(), buf2.Bytes()...), 0o644)
					require.NoError(t, err)
				}()

				s := &playback.Server{
					Address:      "127.0.0.1:9996",
					ReadTimeout:  conf.Duration(10 * time.Second),
					WriteTimeout: conf.Duration(10 * time.Second),
					PathConfs: map[string]*conf.Path{
						"mypath": {
							Name:         "mypath",
							RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
							RecordFormat: conf.RecordFormatFMP4,
						},
					},
					AuthManager: test.NilAuthManager,
					Parent:      test.NilLogger,
				}
				err = s.Initialize()
				require.NoError(t, err)
				defer s.Close()

				u, err := url.Parse("http://myuser:mypass@localhost:9996/get")
				require.NoError(t, err)

				v := url.Values{}
				v.Set("path", "mypath")
				v.Set("start", time.Date(2008, 11, 7, 11, 23, 1, 500000000, time.Local).Format(time.RFC3339Nano))
				v.Set("duration", "3")
				v.Set("format", format)
				u.RawQuery = v.Encode()

				req, err := http.NewRequest(http.MethodGet, u.String(), nil)
				require.NoError(t, err)

				res, err := http.DefaultClient.Do(req)
				require.NoError(t, err)
				defer res.Body.Close()

				require.Equal(t, http.StatusOK, res.StatusCode)

				buf, err := io.ReadAll(res.Body)
				require.NoError(t, err)

				switch format {
				case "fmp4":
					var parts fmp4.Parts
					err = parts.Unmarshal(buf)
					require.NoError(t, err)

					require.Equal(t, fmp4.Parts{
						{
							SequenceNumber: 0,
							Tracks: []*fmp4.PartTrack{
								{
									ID: 1,
									Samples: []*fmp4.Sample{
										{
											Duration:  0,
											PTSOffset: 90000,
											Payload:   []byte{3, 4},
										},
										{
											Duration:        90000,
											PTSOffset:       -90000,
											IsNonSyncSample: true,
											Payload:         []byte{5, 6},
										},
									},
								},
							},
						},
						{
							SequenceNumber: 1,
							Tracks: []*fmp4.PartTrack{
								{
									ID:       2,
									BaseTime: 48000,
									Samples: []*fmp4.Sample{
										{
											Duration: 48000,
											Payload:  []byte{5, 6},
										},
									},
								},
							},
						},
						{
							SequenceNumber: 2,
							Tracks: []*fmp4.PartTrack{
								{
									ID:       1,
									BaseTime: 90000,
									Samples: []*fmp4.Sample{
										{
											Duration: 90000,
											Payload:  []byte{7, 8},
										},
									},
								},
							},
						},
						{
							SequenceNumber: 3,
							Tracks: []*fmp4.PartTrack{
								{
									ID:       1,
									BaseTime: 2 * 90000,
									Samples: []*fmp4.Sample{
										{
											Duration: 90000,
											Payload:  []byte{9, 10},
										},
									},
								},
								{
									ID:       2,
									BaseTime: 2 * 48000,
									Samples: []*fmp4.Sample{
										{
											Duration: 48000,
											Payload:  []byte{7, 8},
										},
									},
								},
							},
						},
					}, parts)

				case "mp4":
					var p pmp4.Presentation
					err = p.Unmarshal(bytes.NewReader(buf))
					require.NoError(t, err)

					sampleData := make(map[int][][]byte)
					for _, track := range p.Tracks {
						samples := make([][]byte, len(track.Samples))
						for i, sample := range track.Samples {
							buf, err = sample.GetPayload()
							require.NoError(t, err)
							samples[i] = buf
							sample.GetPayload = nil
						}
						sampleData[track.ID] = samples
					}

					require.Equal(t, pmp4.Presentation{
						Tracks: []*pmp4.Track{
							{
								ID:         1,
								TimeScale:  90000,
								TimeOffset: -90000,
								Codec: &mcodecs.H264{
									SPS: test.FormatH264.SPS,
									PPS: test.FormatH264.PPS,
								},
								Samples: []*pmp4.Sample{
									{
										Duration:    90000,
										PayloadSize: 2,
									},
									{
										Duration:        90000,
										PTSOffset:       -90000,
										IsNonSyncSample: true,
										PayloadSize:     2,
									},
									{
										Duration:    90000,
										PayloadSize: 2,
									},
									{
										Duration:    90000,
										PayloadSize: 2,
									},
								},
							},
							{
								ID:         2,
								TimeScale:  48000,
								TimeOffset: 48000,
								Codec: &mcodecs.MPEG4Audio{
									Config: mpeg4audio.AudioSpecificConfig{
										Type:          mpeg4audio.ObjectTypeAACLC,
										SampleRate:    48000,
										ChannelCount:  2, //nolint:staticcheck
										ChannelConfig: 2,
									},
								},
								Samples: []*pmp4.Sample{
									{
										Duration:    48000,
										PayloadSize: 2,
									},
									{
										Duration:    48000,
										PayloadSize: 2,
									},
								},
							},
						},
					}, p)

					require.Equal(t, map[int][][]byte{
						1: {
							{3, 4},
							{5, 6},
							{7, 8},
							{9, 10},
						},
						2: {
							{5, 6},
							{7, 8},
						},
					}, sampleData)
				}
			})
		}
	}
}

func TestOnGetDifferentInit(t *testing.T) {
	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
	require.NoError(t, err)

	writeSegment1(t, filepath.Join(dir, "mypath", "2008-11-07_11-22-00-500000.mp4"))
	writeSegment3(t, filepath.Join(dir, "mypath", "2008-11-07_11-23-02-500000.mp4"))

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://myuser:mypass@localhost:9996/get")
	require.NoError(t, err)

	v := url.Values{}
	v.Set("path", "mypath")
	v.Set("start", time.Date(2008, 11, 7, 11, 23, 1, 500000000, time.Local).Format(time.RFC3339Nano))
	v.Set("duration", "2")
	v.Set("format", "fmp4")
	u.RawQuery = v.Encode()

	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	require.Equal(t, http.StatusOK, res.StatusCode)

	buf, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var parts fmp4.Parts
	err = parts.Unmarshal(buf)
	require.NoError(t, err)

	require.Equal(t, fmp4.Parts{
		{
			SequenceNumber: 0,
			Tracks: []*fmp4.PartTrack{
				{
					ID: 1,
					Samples: []*fmp4.Sample{
						{
							Duration:  0,
							PTSOffset: 90000,
							Payload:   []byte{3, 4},
						},
						{
							Duration:        90000,
							PTSOffset:       -90000,
							IsNonSyncSample: true,
							Payload:         []byte{5, 6},
						},
					},
				},
			},
		},
	}, parts)
}

func TestOnGetInMiddleOfLastSample(t *testing.T) {
	for _, format := range []string{"fmp4", "mp4"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()

			err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
			require.NoError(t, err)

			init := fmp4.Init{
				Tracks: []*fmp4.InitTrack{
					{
						ID:        1,
						TimeScale: 90000,
						Codec: &mcodecs.H264{
							SPS: test.FormatH264.SPS,
							PPS: test.FormatH264.PPS,
						},
					},
				},
			}

			func() {
				fpath := filepath.Join(dir, "mypath", "2008-11-07_11-22-00-000000.mp4")

				var buf1 seekablebuffer.Buffer
				err = init.Marshal(&buf1)
				require.NoError(t, err)

				var buf2 seekablebuffer.Buffer
				parts := fmp4.Parts{
					{
						Tracks: []*fmp4.PartTrack{
							{
								ID: 1,
								Samples: []*fmp4.Sample{
									{
										Duration:        1 * 90000,
										IsNonSyncSample: false,
										Payload:         []byte{1, 2},
									},
								},
							},
						},
					},
				}
				err = parts.Marshal(&buf2)
				require.NoError(t, err)

				err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
				require.NoError(t, err)
			}()

			s := &playback.Server{
				Address:      "127.0.0.1:9996",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathConfs: map[string]*conf.Path{
					"mypath": {
						Name:         "mypath",
						RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
						RecordFormat: conf.RecordFormatFMP4,
					},
				},
				AuthManager: test.NilAuthManager,
				Parent:      test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := url.Parse("http://myuser:mypass@localhost:9996/get")
			require.NoError(t, err)

			v := url.Values{}
			v.Set("path", "mypath")
			v.Set("start", time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano))
			v.Set("duration", "3")
			v.Set("format", format)
			u.RawQuery = v.Encode()

			req, err := http.NewRequest(http.MethodGet, u.String(), nil)
			require.NoError(t, err)

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusNotFound, res.StatusCode)
		})
	}
}

func TestOnGetInvalidPath(t *testing.T) {
	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"all_others": {
				Name:         "all_others",
				RecordPath:   filepath.Join(t.TempDir(), "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err := s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://localhost:9996/get")
	require.NoError(t, err)

	for _, invalidPath := range []string{"group/../cam1", "group//cam1"} {
		v := url.Values{}
		v.Set("path", invalidPath)
		v.Set("start", time.Date(2008, 11, 7, 11, 23, 1, 500000000, time.Local).Format(time.RFC3339Nano))
		v.Set("duration", "3")
		u.RawQuery = v.Encode()

		var res *http.Response
		res, err = http.Get(u.String())
		require.NoError(t, err)
		defer res.Body.Close()

		require.Equal(t, http.StatusBadRequest, res.StatusCode)
	}
}

func TestOnGetSegmentLookupStatus(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(blocked, nil, 0o644))

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(10 * time.Second),
		PathConfs: map[string]*conf.Path{
			"missing": {
				Name:         "missing",
				RecordPath:   filepath.Join(dir, "%path", "%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
			"blocked": {
				Name:         "blocked",
				RecordPath:   filepath.Join(blocked, "%path", "%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	for _, ca := range []struct {
		path   string
		status int
	}{
		{"missing", http.StatusNotFound},
		{"blocked", http.StatusInternalServerError},
	} {
		t.Run(ca.path, func(t *testing.T) {
			query := url.Values{
				"path":     {ca.path},
				"start":    {"2008-11-07T11:22:00Z"},
				"duration": {"2"},
			}
			res, err := client.Get("http://127.0.0.1:9996/get?" + query.Encode())
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, ca.status, res.StatusCode)
		})
	}
}

func TestOnGetBetweenSegments(t *testing.T) {
	for _, ca := range []string{
		"idr before",
		"idr after",
	} {
		t.Run(ca, func(t *testing.T) {
			dir := t.TempDir()

			err := os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
			require.NoError(t, err)

			init := fmp4.Init{
				Tracks: []*fmp4.InitTrack{
					{
						ID:        1,
						TimeScale: 90000,
						Codec: &mcodecs.H264{
							SPS: test.FormatH264.SPS,
							PPS: test.FormatH264.PPS,
						},
					},
				},
			}

			func() {
				fpath := filepath.Join(dir, "mypath", "2008-11-07_11-22-00-000000.mp4")

				var buf1 seekablebuffer.Buffer
				err = init.Marshal(&buf1)
				require.NoError(t, err)

				var buf2 seekablebuffer.Buffer
				parts := fmp4.Parts{
					{
						Tracks: []*fmp4.PartTrack{
							{
								ID: 1,
								Samples: []*fmp4.Sample{
									{
										Duration:        1 * 90000,
										IsNonSyncSample: false,
										Payload:         []byte{1, 2},
									},
								},
							},
						},
					},
				}
				err = parts.Marshal(&buf2)
				require.NoError(t, err)

				err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
				require.NoError(t, err)
			}()

			func() {
				fpath := filepath.Join(dir, "mypath", "2008-11-07_11-22-01-000000.mp4")

				var buf1 seekablebuffer.Buffer
				err = init.Marshal(&buf1)
				require.NoError(t, err)

				var buf2 seekablebuffer.Buffer
				parts := fmp4.Parts{
					{
						Tracks: []*fmp4.PartTrack{
							{
								ID: 1,
								Samples: []*fmp4.Sample{
									{
										Duration:        1 * 90000,
										IsNonSyncSample: (ca == "idr before"),
										Payload:         []byte{3, 4},
									},
								},
							},
						},
					},
				}
				err = parts.Marshal(&buf2)
				require.NoError(t, err)

				err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
				require.NoError(t, err)
			}()

			s := &playback.Server{
				Address:      "127.0.0.1:9996",
				ReadTimeout:  conf.Duration(10 * time.Second),
				WriteTimeout: conf.Duration(10 * time.Second),
				PathConfs: map[string]*conf.Path{
					"mypath": {
						Name:         "mypath",
						RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
						RecordFormat: conf.RecordFormatFMP4,
					},
				},
				AuthManager: test.NilAuthManager,
				Parent:      test.NilLogger,
			}
			err = s.Initialize()
			require.NoError(t, err)
			defer s.Close()

			u, err := url.Parse("http://myuser:mypass@localhost:9996/get")
			require.NoError(t, err)

			v := url.Values{}
			v.Set("path", "mypath")
			v.Set("start", time.Date(2008, 11, 7, 11, 22, 0, 500000000, time.Local).Format(time.RFC3339Nano))
			v.Set("duration", "3")
			v.Set("format", "fmp4")
			u.RawQuery = v.Encode()

			req, err := http.NewRequest(http.MethodGet, u.String(), nil)
			require.NoError(t, err)

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, http.StatusOK, res.StatusCode)

			buf, err := io.ReadAll(res.Body)
			require.NoError(t, err)

			var parts fmp4.Parts
			err = parts.Unmarshal(buf)
			require.NoError(t, err)

			switch ca {
			case "idr before":
				require.Equal(t, fmp4.Parts{
					{
						SequenceNumber: 0,
						Tracks: []*fmp4.PartTrack{
							{
								ID:       1,
								BaseTime: 45000,
								Samples: []*fmp4.Sample{
									{
										Duration: 0,
										Payload:  []byte{1, 2},
									},
									{
										Duration:        90000,
										Payload:         []byte{3, 4},
										IsNonSyncSample: true,
									},
								},
							},
						},
					},
				}, parts)

			case "idr after":
				require.Equal(t, fmp4.Parts{
					{
						SequenceNumber: 0,
						Tracks: []*fmp4.PartTrack{
							{
								ID:       1,
								BaseTime: 45000,
								Samples: []*fmp4.Sample{
									{
										Duration: 90000,
										Payload:  []byte{3, 4},
									},
								},
							},
						},
					},
				}, parts)
			}
		})
	}
}

func TestOnGetRecordingPartLayout(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2008, 11, 7, 11, 22, 0, 0, time.Local)
	fpath := filepath.Join(dir, "mypath", "2008-11-07_11-22-00-000000.mp4")
	require.NoError(t, os.Mkdir(filepath.Dir(fpath), 0o755))
	test.WriteRecordingSegment(t, fpath, 2*time.Second, false)
	segment, err := os.ReadFile(fpath)
	require.NoError(t, err)

	moofs, err := amp4.ExtractBox(bytes.NewReader(segment), nil, amp4.BoxPath{amp4.BoxTypeMoof()})
	require.NoError(t, err)
	require.Len(t, moofs, 2)
	secondMoof := moofs[1].Offset
	secondMdat := secondMoof + moofs[1].Size

	truns, err := amp4.ExtractBox(bytes.NewReader(segment), nil,
		amp4.BoxPath{amp4.BoxTypeMoof(), amp4.BoxTypeTraf(), amp4.BoxTypeTrun()})
	require.NoError(t, err)
	require.Len(t, truns, 2)
	trun := truns[0].Offset

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	t.Cleanup(s.Close)

	get := func(t *testing.T, format string, data []byte, status int) []byte {
		t.Helper()
		require.NoError(t, os.WriteFile(fpath, data, 0o644))
		query := url.Values{
			"path":     {"mypath"},
			"start":    {start.Format(time.RFC3339)},
			"duration": {"2"},
			"format":   {format},
		}
		client := &http.Client{Timeout: 5 * time.Second}
		res, getErr := client.Get("http://127.0.0.1:9996/get?" + query.Encode())
		require.NoError(t, getErr)
		defer res.Body.Close()
		body, readErr := io.ReadAll(res.Body)
		require.NoError(t, readErr)
		require.Equal(t, status, res.StatusCode, "%s", body)
		return body
	}

	for _, format := range []string{"fmp4", "mp4"} {
		t.Run(format, func(t *testing.T) {
			firstPart := get(t, format, segment[:secondMoof], http.StatusOK)
			require.NotEmpty(t, firstPart)
			require.NotEqual(t, firstPart, get(t, format, segment, http.StatusOK))

			for _, ca := range []struct {
				name string
				end  uint64
			}{
				{"partial moof header", secondMoof + 4},
				{"partial moof payload", secondMdat - 1},
				{"partial mdat header", secondMdat + 4},
				{"partial mdat payload", uint64(len(segment) - 1)},
			} {
				t.Run(ca.name, func(t *testing.T) {
					require.Equal(t, firstPart, get(t, format, segment[:ca.end], http.StatusOK))
				})
			}

			t.Run("trun exceeds traf", func(t *testing.T) {
				data := bytes.Clone(segment)
				binary.BigEndian.PutUint32(data[trun:], uint32(truns[0].Size)+1)
				require.Contains(t, string(get(t, format, data, http.StatusInternalServerError)), "invalid trun box size")
			})

			t.Run("trun starts outside mdat", func(t *testing.T) {
				data := bytes.Clone(segment)
				binary.BigEndian.PutUint32(data[trun+16:], 0)
				require.Contains(t, string(get(t, format, data, http.StatusInternalServerError)),
					"trun data offset is outside mdat")
			})

			t.Run("sample extends past mdat", func(t *testing.T) {
				data := bytes.Clone(segment)
				binary.BigEndian.PutUint32(data[trun+24:], 3)
				require.Contains(t, string(get(t, format, data, http.StatusInternalServerError)), "trun samples extend past mdat")
			})
		})
	}
}

func TestOnGetIncompleteSegmentHeader(t *testing.T) {
	dir := t.TempDir()
	pathDir := filepath.Join(dir, "mypath")
	require.NoError(t, os.Mkdir(pathDir, 0o755))

	fixturePath := filepath.Join(dir, "fixture.mp4")
	test.WriteRecordingSegment(t, fixturePath, 2*time.Second, false)
	complete, err := os.ReadFile(fixturePath)
	require.NoError(t, err)
	moovs, err := amp4.ExtractBox(bytes.NewReader(complete), nil, amp4.BoxPath{amp4.BoxTypeMoov()})
	require.NoError(t, err)
	require.Len(t, moovs, 1)
	incomplete := complete[:moovs[0].Offset+moovs[0].Size-1]

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	t.Cleanup(s.Close)

	start := time.Date(2008, 11, 7, 11, 22, 0, 0, time.Local)
	segmentNames := []string{
		"2008-11-07_11-22-00-000000.mp4",
		"2008-11-07_11-22-02-000000.mp4",
		"2008-11-07_11-22-03-000000.mp4",
	}
	client := &http.Client{Timeout: 5 * time.Second}

	for _, format := range []string{"fmp4", "mp4"} {
		for _, ca := range []struct {
			name     string
			segments [][]byte
			status   int
			baseTime uint64
		}{
			{"no readable headers", [][]byte{nil, incomplete}, http.StatusNotFound, 0},
			{"skip leading incomplete headers", [][]byte{nil, incomplete, complete}, http.StatusOK, 3 * 90000},
			{"stop at later incomplete header", [][]byte{complete, incomplete, complete}, http.StatusOK, 0},
			{"reject malformed header", [][]byte{[]byte("bad-data"), complete}, http.StatusInternalServerError, 0},
		} {
			t.Run(format+"/"+ca.name, func(t *testing.T) {
				for i, data := range ca.segments {
					fpath := filepath.Join(pathDir, segmentNames[i])
					require.NoError(t, os.WriteFile(fpath, data, 0o644))
					t.Cleanup(func() { require.NoError(t, os.Remove(fpath)) })
				}

				query := url.Values{
					"path":     {"mypath"},
					"start":    {start.Format(time.RFC3339)},
					"duration": {"5"},
					"format":   {format},
				}
				res, requestErr := client.Get("http://127.0.0.1:9996/get?" + query.Encode())
				require.NoError(t, requestErr)
				defer res.Body.Close()
				body, readErr := io.ReadAll(res.Body)
				require.NoError(t, readErr)
				require.Equal(t, ca.status, res.StatusCode, "%s", body)
				if ca.status != http.StatusOK {
					return
				}

				if format == "fmp4" {
					var parts fmp4.Parts
					require.NoError(t, parts.Unmarshal(body))
					require.Len(t, parts, 2)
					require.Equal(t, ca.baseTime, parts[0].Tracks[0].BaseTime)
				} else {
					var presentation pmp4.Presentation
					require.NoError(t, presentation.Unmarshal(bytes.NewReader(body)))
					require.Len(t, presentation.Tracks, 1)
					require.Len(t, presentation.Tracks[0].Samples, 2)
					require.Equal(t, int32(ca.baseTime), presentation.Tracks[0].TimeOffset)
				}
			})
		}
	}
}

func TestOnGetAudioCodecParameters(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "mypath"), 0o755))

	var init fmp4.Init
	part := &fmp4.Part{}
	for i, codec := range []mcodecs.Codec{
		// Older recordings used mapping family 0 even for multichannel Opus.
		&mcodecs.Opus{ChannelCount: 6},
		&mcodecs.Opus{
			ChannelCount:         6,
			ChannelMappingFamily: 255,
			StreamCount:          6,
			ChannelMapping:       []uint8{0, 1, 2, 3, 4, 5},
		},
		// Dual mono has the same channel count as stereo, but a different Acmod.
		&mcodecs.AC3{Bsid: 8, Acmod: 0, BitRateCode: 7},
		// Two extra channel pairs in a dependent substream, for ten channels total.
		&mcodecs.EAC3{DataRate: 640, Acmod: 7, LfeOn: true, NumDepSub: 1, ChanLoc: 3},
	} {
		id := i + 1
		init.Tracks = append(init.Tracks, &fmp4.InitTrack{ID: id, TimeScale: 48000, Codec: codec})
		part.Tracks = append(part.Tracks, &fmp4.PartTrack{
			ID: id,
			Samples: []*fmp4.Sample{
				{Duration: 960, Payload: []byte{1}},
				{Duration: 960, Payload: []byte{2}},
			},
		})
	}
	var header seekablebuffer.Buffer
	require.NoError(t, init.Marshal(&header))

	var parsedInit fmp4.Init
	require.NoError(t, parsedInit.Unmarshal(bytes.NewReader(header.Bytes())))
	expected := make([]mcodecs.Codec, len(parsedInit.Tracks))
	for i, track := range parsedInit.Tracks {
		expected[i] = track.Codec
	}

	parts := fmp4.Parts{part}
	var fragment seekablebuffer.Buffer
	require.NoError(t, parts.Marshal(&fragment))
	start := time.Date(2008, 11, 7, 11, 22, 0, 0, time.Local)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mypath", "2008-11-07_11-22-00-000000.mp4"),
		append(header.Bytes(), fragment.Bytes()...), 0o644))

	s := &playback.Server{
		Address:      "127.0.0.1:0",
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(t, s.Initialize())
	defer s.Close()

	for _, format := range []string{"fmp4", "mp4"} {
		t.Run(format, func(t *testing.T) {
			query := url.Values{
				"path":     {"mypath"},
				"start":    {start.Format(time.RFC3339)},
				"duration": {"1"},
				"format":   {format},
			}
			res := httptest.NewRecorder()
			s.HTTPHandler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/get?"+query.Encode(), nil))
			require.Equal(t, http.StatusOK, res.Code, "%s", res.Body)

			var codecs []mcodecs.Codec
			if format == "fmp4" {
				var out fmp4.Init
				require.NoError(t, out.Unmarshal(bytes.NewReader(res.Body.Bytes())))
				for _, track := range out.Tracks {
					codecs = append(codecs, track.Codec)
				}
			} else {
				var out pmp4.Presentation
				require.NoError(t, out.Unmarshal(bytes.NewReader(res.Body.Bytes())))
				for _, track := range out.Tracks {
					codecs = append(codecs, track.Codec)
				}
			}
			require.Equal(t, expected, codecs)
		})
	}
}

func writeLargeSegment(t *testing.T, fpath string, samples int, sampleSize int) {
	t.Helper()

	init := fmp4.Init{
		Tracks: []*fmp4.InitTrack{{
			ID:        1,
			TimeScale: 90000,
			Codec: &mcodecs.H264{
				SPS: test.FormatH264.SPS,
				PPS: test.FormatH264.PPS,
			},
		}},
	}

	var buf1 seekablebuffer.Buffer
	err := init.Marshal(&buf1)
	require.NoError(t, err)

	partSamples := make([]*fmp4.Sample, samples)
	for i := range partSamples {
		partSamples[i] = &fmp4.Sample{
			Duration: 90000,
			Payload:  make([]byte, sampleSize),
		}
	}

	var buf2 seekablebuffer.Buffer
	parts := fmp4.Parts{{
		Tracks: []*fmp4.PartTrack{{
			ID:      1,
			Samples: partSamples,
		}},
	}}
	err = parts.Marshal(&buf2)
	require.NoError(t, err)

	err = os.WriteFile(fpath, append(buf1.Bytes(), buf2.Bytes()...), 0o644)
	require.NoError(t, err)
}

func readGetResponse(t *testing.T, u *url.URL, pauseAfterFirstRead time.Duration) int {
	t.Helper()

	conn, err := net.Dial("tcp", u.Host)
	require.NoError(t, err)
	defer conn.Close()

	err = conn.SetDeadline(time.Now().Add(20 * time.Second))
	require.NoError(t, err)

	_, err = conn.Write([]byte("GET " + u.RequestURI() + " HTTP/1.1\r\nHost: " + u.Host + "\r\nConnection: close\r\n\r\n"))
	require.NoError(t, err)

	first := make([]byte, 1024)
	n, err := conn.Read(first)
	require.NoError(t, err)
	total := n

	time.Sleep(pauseAfterFirstRead)

	rest, err := io.Copy(io.Discard, conn)
	require.NoError(t, err)

	return total + int(rest)
}

func TestOnGetReaderPausingLongerThanWriteTimeout(t *testing.T) {
	dir, err := os.MkdirTemp("", "mediamtx-playback")
	require.NoError(t, err)
	defer os.RemoveAll(dir)

	err = os.Mkdir(filepath.Join(dir, "mypath"), 0o755)
	require.NoError(t, err)

	// large enough to fill the socket buffers of server and client
	writeLargeSegment(t, filepath.Join(dir, "mypath", "2008-11-07_11-23-01-500000.mp4"), 40, 512*1024)

	s := &playback.Server{
		Address:      "127.0.0.1:9996",
		ReadTimeout:  conf.Duration(10 * time.Second),
		WriteTimeout: conf.Duration(500 * time.Millisecond),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	err = s.Initialize()
	require.NoError(t, err)
	defer s.Close()

	u, err := url.Parse("http://127.0.0.1:9996/get")
	require.NoError(t, err)

	v := url.Values{}
	v.Set("path", "mypath")
	v.Set("start", time.Date(2008, 11, 7, 11, 23, 1, 500000000, time.Local).Format(time.RFC3339Nano))
	v.Set("duration", "40")
	v.Set("format", "fmp4")
	u.RawQuery = v.Encode()

	expected := readGetResponse(t, u, 0)
	require.Greater(t, expected, 20*1024*1024)

	require.Equal(t, expected, readGetResponse(t, u, 2*time.Second))
}

func writeOnGetBenchmarkSegment(b *testing.B, fpath string, partCount int) {
	b.Helper()

	require.NoError(b, os.MkdirAll(filepath.Dir(fpath), 0o755))
	f, err := os.Create(fpath)
	require.NoError(b, err)
	defer f.Close()

	const videoTimeScale = 90000
	const audioTimeScale = 48000
	init := fmp4.Init{Tracks: []*fmp4.InitTrack{
		{
			ID:        1,
			TimeScale: videoTimeScale,
			Codec: &mcodecs.H264{
				SPS: test.FormatH264.SPS,
				PPS: test.FormatH264.PPS,
			},
		},
		{
			ID:        2,
			TimeScale: audioTimeScale,
			Codec: &mcodecs.MPEG4Audio{
				Config: mpeg4audio.AudioSpecificConfig{
					Type:          mpeg4audio.ObjectTypeAACLC,
					SampleRate:    audioTimeScale,
					ChannelConfig: 2,
				},
			},
		},
	}}
	require.NoError(b, init.Marshal(f))

	videoPayload := make([]byte, 2048)
	video := make([]*fmp4.Sample, 30)
	for i := range video {
		video[i] = &fmp4.Sample{
			Duration:        videoTimeScale / 30,
			IsNonSyncSample: i != 0,
			Payload:         videoPayload,
		}
	}
	const aacFrameDuration = 1024
	audioSample := &fmp4.Sample{Duration: aacFrameDuration, Payload: make([]byte, 256)}
	audio := make([]*fmp4.Sample, (audioTimeScale+aacFrameDuration-1)/aacFrameDuration)
	for i := range audio {
		audio[i] = audioSample
	}

	var buf seekablebuffer.Buffer
	for i := range partCount {
		audioStart := (i*audioTimeScale + aacFrameDuration - 1) / aacFrameDuration
		audioEnd := ((i+1)*audioTimeScale + aacFrameDuration - 1) / aacFrameDuration
		part := fmp4.Part{
			SequenceNumber: uint32(i + 1),
			Tracks: []*fmp4.PartTrack{
				{ID: 1, BaseTime: uint64(i * videoTimeScale), Samples: video},
				{ID: 2, BaseTime: uint64(audioStart * aacFrameDuration), Samples: audio[:audioEnd-audioStart]},
			},
		}
		require.NoError(b, part.Marshal(&buf))
		_, err = f.Write(buf.Bytes())
		require.NoError(b, err)
		buf.Reset()
	}
}

func BenchmarkOnGet(b *testing.B) {
	const partCount = 120
	dir := b.TempDir()
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)
	writeOnGetBenchmarkSegment(b, filepath.Join(dir, "mypath", "2024-01-01_00-00-00-000000.mp4"), partCount)

	socket := filepath.Join(dir, "http.sock")
	s := &playback.Server{
		Address:      "unix://" + socket,
		ReadTimeout:  conf.Duration(5 * time.Second),
		WriteTimeout: conf.Duration(5 * time.Second),
		PathConfs: map[string]*conf.Path{
			"mypath": {
				Name:         "mypath",
				RecordPath:   filepath.Join(dir, "%path/%Y-%m-%d_%H-%M-%S-%f"),
				RecordFormat: conf.RecordFormatFMP4,
			},
		},
		AuthManager: test.NilAuthManager,
		Parent:      test.NilLogger,
	}
	require.NoError(b, s.Initialize())
	b.Cleanup(s.Close)

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	b.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	for _, format := range []string{"fmp4", "mp4"} {
		for _, ca := range []struct {
			name     string
			offset   int
			duration int
		}{
			{"full", 0, partCount},
			{"seek", partCount - 3, 3},
		} {
			b.Run(format+"/"+ca.name, func(b *testing.B) {
				query := url.Values{
					"path":     {"mypath"},
					"start":    {start.Add(time.Duration(ca.offset) * time.Second).Format(time.RFC3339)},
					"duration": {strconv.Itoa(ca.duration)},
					"format":   {format},
				}
				uri := "http://localhost/get?" + query.Encode()

				var size int64
				b.ReportAllocs()
				for b.Loop() {
					res, err := client.Get(uri)
					if err != nil {
						b.Fatal(err)
					}
					size, err = io.Copy(io.Discard, res.Body)
					res.Body.Close()
					if err != nil || res.StatusCode != http.StatusOK || size == 0 {
						b.Fatalf("GET: status %d, received %d bytes: %v", res.StatusCode, size, err)
					}
				}
				b.SetBytes(size)
			})
		}
	}
}
