package s3m

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

var (
	ErrInvalidFormat = errors.New("s3m: invalid format")
)

type s3mHeader struct {
	name string
}

func LoadS3M(rd io.Reader) error {
	buf := make([]byte, 1024)
	if _, err := io.ReadFull(rd, buf[:0x60]); err != nil {
		return err
	}

	if buf[0x1c] != 0x1a || buf[0x1d] != 16 { // File type 16=s3m
		return ErrInvalidFormat
	}

	header := s3mHeader{}

	nameLen := bytes.IndexByte(buf[:28], 0)
	if nameLen < 0 {
		nameLen = 28
	}
	header.name = string(buf[:nameLen])

	flags1 := buf[0x26]
	println(flags1)

	ordNum := int(buf[0x21])<<8 | int(buf[0x20])
	insNum := int(buf[0x23])<<8 | int(buf[0x22])
	patNum := int(buf[0x25])<<8 | int(buf[0x24])
	fmt.Printf("%04x\n", ordNum)
	fmt.Printf("%04x\n", insNum)
	fmt.Printf("%04x\n", patNum)

	for i := 0; i < ordNum; i++ {
		if _, err := io.ReadFull(rd, buf[:1]); err != nil {
			return err
		}
		println(buf[0])
	}

	fmt.Printf("%+v\n", header)

	return nil
}
