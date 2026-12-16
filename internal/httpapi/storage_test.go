package httpapi

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestStorageCommandAllowlist(t *testing.T) {
	for _, data := range []string{
		`{"action":"create","kind":"local","bucket":"private","name":"A"}`,
		`{"action":"create","kind":"s3","bucket":"private","name":"A","endpoint":"https://test.invalid","region":"auto","accessKey":"id","secretKey":"value","pathStyle":true}`,
		`{"action":"rotate","id":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2","accessKey":"id","secretKey":"value"}`,
	} {
		_, ok := decodeStorage([]byte(data))
		require.True(t, ok)
	}
	for _, data := range []string{
		`{"action":"create","kind":"local","bucket":"private","name":"A","accessKey":"id"}`,
		`{"action":"rotate","id":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2","endpoint":"https://test.invalid","accessKey":"id","secretKey":"value"}`,
		`{"action":"rotate","id":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2","accessKey":"id","secretKey":"value","secret\u004bey":"duplicate"}`,
		`{"action":"probe","ID":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2"}`,
		`{"action":"probe","id":"anything"}`,
		`{"action":"primary","id":null}`,
		`{"action":"migrate","id":"9a8ef9b0-3a9d-48aa-bfc0-248ba61b76a2"}`,
	} {
		_, ok := decodeStorage([]byte(data))
		require.False(t, ok)
	}
}

func TestTransferFairness(t *testing.T) {
	s := &server{transfers: make(map[string]int)}
	a, b := s.reserveSlot("a"), s.reserveSlot("a")
	require.Nil(t, s.reserveSlot("a"))
	c, d := s.reserveSlot("b"), s.reserveSlot("c")
	require.Nil(t, s.reserveSlot("d"))
	a()
	e := s.reserveSlot("d")
	require.NotNil(t, e)
	b()
	c()
	d()
	e()
	require.Empty(t, s.transfers)
}
