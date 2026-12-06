package json

import (
	"bytes"
	"encoding/json/v2"
	json2 "encoding/json/v2"
	"io"
)

type DecodingOptions struct {
	Strict bool
}

func Decode(data []byte, dest any) error {
	return DecodeWithOptions(data, dest, DecodingOptions{})
}

func DecodeWithOptions(data []byte, dest any, opts DecodingOptions) error {
	return DecodeFromWithOptions(bytes.NewReader(data), dest, opts)
}

func DecodeFrom(r io.Reader, dest any) error {
	return DecodeFromWithOptions(r, dest, DecodingOptions{})
}

func DecodeFromWithOptions(r io.Reader, dest any, opts DecodingOptions) error {
	var opts2 []json2.Options

	if opts.Strict {
		opts2 = append(opts2, json2.RejectUnknownMembers(true))
	}

	if err := json.UnmarshalRead(r, dest, opts2...); err != nil {
		return TranslateError(err)
	}

	return Validate(dest)
}
