// Package id makes unique ids that sort by the time they were made: UUID
// version 7 (RFC 9562).
//
//	id.New() // "019b6a3e-5c1f-7a52-9d0e-3f1c8a7b2e44"
//
// New rows go to the end of a primary key index instead of random places,
// and ORDER BY id is the order of creation. An id shows when it was made
// ([Time]); do not use it as a secret.
package id

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"time"
)

// last is the time part of the newest id: Unix milliseconds << 12, plus a
// 12-bit fraction of the millisecond.
var last atomic.Int64

// New returns a new id. Ids made one after the other in one process always
// sort in that order, even within a millisecond or if the clock goes back;
// between processes they sort by their clocks. It is safe for concurrent
// use.
func New() string {
	now := time.Now()
	ms := now.UnixMilli()
	stamp := ms<<12 | (now.UnixNano()-ms*1e6)<<12/1e6
	for {
		prev := last.Load()
		stamp = max(stamp, prev+1)
		if last.CompareAndSwap(prev, stamp) {
			break
		}
	}
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(stamp>>12)<<16|7<<12|uint64(stamp&0xfff)) //nolint:gosec // stamp is positive
	_, _ = rand.Read(b[8:])                                                            // never fails
	b[8] = b[8]&0x3f | 0x80                                                            // variant
	return format(b)
}

// Time returns the time an id was made, to the millisecond. It fails if s
// is not a version 7 UUID in the form [New] returns.
func Time(s string) (time.Time, error) {
	b, err := parse(s)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(int64(binary.BigEndian.Uint64(b[:8]) >> 16)), nil //nolint:gosec // 48 bits
}

// Valid reports whether s has the form [New] returns: a lower-case version 7
// UUID. Use it to refuse bad ids before asking the database.
func Valid(s string) bool {
	_, err := parse(s)
	return err == nil
}

var errFormat = errors.New("id: not a version 7 UUID")

func parse(s string) (b [16]byte, err error) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return b, errFormat
	}
	compact := s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	if _, err := hex.Decode(b[:], []byte(compact)); err != nil {
		return b, errFormat
	}
	if b[6]>>4 != 7 || b[8]>>6 != 2 || format(b) != s {
		return b, errFormat
	}
	return b, nil
}

func format(b [16]byte) string {
	var out [36]byte
	hex.Encode(out[:8], b[:4])
	hex.Encode(out[9:13], b[4:6])
	hex.Encode(out[14:18], b[6:8])
	hex.Encode(out[19:23], b[8:10])
	hex.Encode(out[24:], b[10:])
	out[8], out[13], out[18], out[23] = '-', '-', '-', '-'
	return string(out[:])
}
