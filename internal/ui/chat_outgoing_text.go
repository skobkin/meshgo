package ui

import (
	"strings"

	"github.com/skobkin/meshgo/internal/textutil"
)

const maxTextMessageBytes = 200

type preparedOutgoingText struct {
	body      string
	byteCount int
}

func prepareOutgoingText(input string, compactCyrillic bool) preparedOutgoingText {
	body := strings.TrimSpace(input)
	if compactCyrillic {
		body = textutil.OptimizeUTF8StringWithHomoglyphs(body)
	}

	return preparedOutgoingText{
		body:      body,
		byteCount: len([]byte(body)),
	}
}
