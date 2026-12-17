//go:build (linux && arm) || (linux && arm64)

package rpicamera

import (
	"encoding/binary"
	"syscall"
)

func syscallReadAll(fd int, buf []byte) error {
	size := len(buf)
	read := 0

	for {
		n, err := syscall.Read(fd, buf[read:size])
		if err != nil {
			return err
		}

		read += n
		if read >= size {
			break
		}
	}

	return nil
}

type pipe struct {
	readFD  int
	writeFD int
}

func newPipe() (*pipe, error) {
	fds := make([]int, 2)
	err := syscall.Pipe(fds)
	if err != nil {
		return nil, err
	}

	return &pipe{
		readFD:  fds[0],
		writeFD: fds[1],
	}, nil
}

func (p *pipe) close() {
	syscall.Close(p.readFD)
	syscall.Close(p.writeFD)
}

func (p *pipe) read() ([]byte, error) {
	buf := make([]byte, 4)
	err := syscallReadAll(p.readFD, buf)
	if err != nil {
		return nil, err
	}

	le := int(binary.LittleEndian.Uint32(buf))
	buf = make([]byte, le)

	err = syscallReadAll(p.readFD, buf)
	if err != nil {
		return nil, err
	}

	return buf, nil
}

func (p *pipe) write(byts []byte) error {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(len(byts)))
	_, err := syscall.Write(p.writeFD, buf[:])
	if err != nil {
		return err
	}

	_, err = syscall.Write(p.writeFD, byts)
	return err
}
