package daemon

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
)

// What the RPCs that answer in pages have in common: ListSessions,
// ListReflectorSessions and GetSessionStats.

const (
	// maxPageOctets is the most a page may take, with a margin below the
	// 4 MiB that gRPC clients accept by default.
	//
	//declscope:shared // sessionPage and statsPage end a page there; the tests of every page check it
	maxPageOctets = 3 << 20
	// maxPageToken bounds the page_token of a request. The longest one, for a
	// flow between two IPv6 addresses with zones, is well below it.
	//
	//declscope:shared(test) // the tests of the page tokens exceed it
	maxPageToken = 512
)

// pageLimit is the number of entries of a page for the limit of a request.
//
//declscope:shared // every paged RPC reads its limit with it
func pageLimit(limit uint32, most int) int {
	if limit == 0 || uint64(limit) > uint64(most) { //nolint:gosec // G115: most is a positive constant
		return most
	}
	return int(limit)
}

// pageAfter returns the entries of the sorted list after last, which need not
// be in the list any more.
//
//declscope:shared // sessionPage and reflectorPage continue with it
func pageAfter[E, K any](list []E, last K, compare func(E, K) int) []E {
	i, found := slices.BinarySearchFunc(list, last, compare)
	if found {
		i++
	}
	return list[i:]
}

// errPageToken refuses a page_token that no response had.
//
//declscope:shared // every paged RPC answers with it
func errPageToken() error {
	return invalid("page_token is not the next_page_token of a response")
}

// encodePageToken returns the page token of the entry with the sort key
// fields, in base64 since clients are not to read it. It names the last entry
// of its page rather than an offset, which entries ending in between would
// shift.
//
//declscope:shared // every paged RPC builds its tokens with it
func encodePageToken(fields ...string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(fields, "/")))
}

// decodePageToken is the inverse of encodePageToken.
//
//declscope:shared // every paged RPC reads its tokens with it
func decodePageToken(token string) ([]string, error) {
	if len(token) > maxPageToken {
		return nil, errors.New("too long")
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, err
	}
	return strings.Split(string(b), "/"), nil
}
