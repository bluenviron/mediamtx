package gb28181

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"
)

var testHeader = []byte{
	0, 0, 1, 0xba, 0x44, 0, 4, 0, 4, 1, 0, 0, 3, 0xfa, 0xff, 0xff,
	0, 0, 1, 0xbb, 0, 6, 0x80, 4, 0xe4, 4, 0xe1, 0x7f,
}

var testMap = []byte{
	0, 0, 1, 0xbc, 0, 22, 0xe0, 0xff, 0, 2, 0x40, 0, 0, 10,
	H265, 0xe1, 0, 2, 0x42, 0, PCMA, 0xc0, 0, 0, 0, 0, 0, 0,
}

func testPES(id byte, pts int64, payload []byte) []byte {
	b := []byte{0, 0, 1, id, 0, 0, 0x80, 0, 0}
	if pts >= 0 {
		b[7], b[8] = 0x80, 5
		b = append(b, 0x21|byte(pts>>29)&14, byte(pts>>22),
			byte(pts>>14)&0xfe|1, byte(pts>>7), byte(pts<<1)|1)
	}
	b = append(b, payload...)
	binary.BigEndian.PutUint16(b[4:], uint16(len(b)-6))
	return b
}

func TestDecoder(t *testing.T) {
	video := bytes.Repeat([]byte{0x26, 1}, 40000)
	audio := []byte{0, 0, 1, 0xba, 1, 2, 3}
	data := bytes.Join([][]byte{
		testHeader, testMap,
		testPES(0xe1, 1<<33-1234, video[:60000]),
		testPES(0xe1, -1, video[60000:]),
		testPES(0xc0, 1<<33-1000, audio),
		testPES(0xc0, 800, audio),
		testHeader, testPES(0xe1, 2000, video[:10]),
	}, nil)
	var d Decoder
	var packs []Pack
	seq := uint16(65530)
	for pos := 0; pos < len(data); {
		size := min(1199, len(data)-pos)
		if pos < 100 {
			size = 1 // split every PS, PSM and PES header field
		}
		buf := bytes.Clone(data[pos : pos+size])
		pos += size
		out, err := d.Decode(&rtp.Packet{Header: rtp.Header{
			SequenceNumber: seq, Marker: pos == len(data),
		}, Payload: buf})
		require.NoError(t, err)
		clear(buf)
		packs = append(packs, out...)
		seq++
	}
	require.Equal(t, []Pack{
		{VideoType: H265, AudioType: PCMA, Video: Frame{PTS: 1<<33 - 1234, Data: video},
			Audio: []Frame{{PTS: 1<<33 - 1000, Data: audio}, {PTS: 1<<33 + 800, Data: audio}}},
		{VideoType: H265, AudioType: PCMA, Video: Frame{PTS: 1<<33 + 2000, Data: video[:10]}},
	}, packs)
}

func TestDecoderAudioPESAfterMarker(t *testing.T) {
	var d Decoder
	decode := func(seq uint16, marker bool, data []byte) []Pack {
		t.Helper()
		packs, err := d.Decode(&rtp.Packet{
			Header:  rtp.Header{SequenceNumber: seq, Marker: marker},
			Payload: data,
		})
		require.NoError(t, err)
		return packs
	}
	first := bytes.Join([][]byte{testHeader, testMap, testPES(0xe1, 0, []byte{1})}, nil)
	require.Len(t, decode(1, true, first), 1)

	audio := testPES(0xc0, 9000, []byte{2, 3})
	require.Empty(t, decode(2, false, audio[:2]))
	require.Equal(t, []Pack{{
		VideoType: H265, AudioType: PCMA, Audio: []Frame{{PTS: 9000, Data: []byte{2, 3}}},
	}}, decode(3, true, audio[2:]))
	require.Len(t, decode(4, true, audio), 1)
}

func TestDecoderRecovery(t *testing.T) {
	var d Decoder
	data := bytes.Join([][]byte{testHeader, testMap, testPES(0xe1, -1, []byte{1, 2, 3})}, nil)
	decode := func(seq uint16, ts uint32, marker bool, payload []byte) ([]Pack, error) {
		return d.Decode(&rtp.Packet{Header: rtp.Header{
			SequenceNumber: seq, Timestamp: ts, Marker: marker,
		}, Payload: payload})
	}

	packs, err := decode(1, 0, false, data[:len(data)-1])
	require.NoError(t, err)
	require.Empty(t, packs)
	packs, err = decode(3, 1<<32-30, true, append([]byte{4}, data...))
	require.Error(t, err)
	require.Len(t, packs, 1)
	require.Equal(t, int64(1<<32-30), packs[0].Video.PTS)

	packs, err = decode(4, 10, true, data)
	require.NoError(t, err)
	require.Equal(t, int64(1<<32+10), packs[0].Video.PTS)

	for i, bad := range [][]byte{
		{0, 0, 1, 0xbc, 0, 1, 0},
		{0, 0, 1, 0xe1, 0, 4, 0x80, 0x80, 0, 1},
		{0, 0, 1, 0xe1, 0xff, 0xff, 1},
		{1, 2, 3, 4},
	} {
		packs, err = decode(uint16(5+i), 100, true, bytes.Join([][]byte{testHeader, bad}, nil))
		require.Error(t, err)
		require.Empty(t, packs)
	}
	packs, err = decode(9, 200, true, data)
	require.NoError(t, err)
	require.Len(t, packs, 1)
}

func FuzzDecoder(f *testing.F) {
	f.Add(bytes.Join([][]byte{testHeader, testMap, testPES(0xc0, 1234, []byte{5})}, nil))
	f.Fuzz(func(_ *testing.T, data []byte) {
		var d Decoder
		for i := 0; i < len(data); i += 1200 {
			end := min(i+1200, len(data))
			_, _ = d.Decode(&rtp.Packet{Header: rtp.Header{
				SequenceNumber: uint16(i / 1200), Marker: end == len(data),
			}, Payload: data[i:end]})
		}
	})
}
