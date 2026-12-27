package traefik_add_trace_id_header_2

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cdwiegand/traefik-add-trace-id-header-2/ulid"
)

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-([0-9a-f])[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	ulidPattern = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
)

func mustBeUUID(t *testing.T, s string, version byte) {
	t.Helper()
	m := uuidPattern.FindStringSubmatch(s)
	if m == nil || m[1][0] != version {
		t.Fatalf("%q is not an RFC 9562 UUIDv%c", s, version)
	}
}

// ulidTimestamp decodes the 48-bit millisecond timestamp in a ULID's first 10 characters.
func ulidTimestamp(id string) uint64 {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var ms uint64
	for _, c := range id[:10] {
		ms = ms<<5 | uint64(strings.IndexRune(alphabet, c))
	}
	return ms
}

func TestTraceIDFormats(t *testing.T) {
	for _, gen := range []string{"4", "7", "L"} {
		t.Run(gen, func(t *testing.T) {
			before := time.Now().Add(-time.Second)
			id, err := (&TraceIDHeader{uuidGen: gen}).GenerateTraceID()
			if err != nil {
				t.Fatal(err)
			}
			switch gen {
			case "4", "7":
				mustBeUUID(t, id, gen[0])
			case "L":
				if !ulidPattern.MatchString(id) {
					t.Fatalf("%q is not a Crockford base32 ULID", id)
				}
				if ts := ulid.Time(ulidTimestamp(id)); ts.Before(before) || ts.After(time.Now().Add(time.Second)) {
					t.Fatalf("ULID timestamp %v is not the current time", ts)
				}
			}
		})
	}
}

func TestTraceIDsAreUnique(t *testing.T) {
	for _, gen := range []string{"4", "7", "L"} {
		t.Run(gen, func(t *testing.T) {
			g := &TraceIDHeader{uuidGen: gen}
			seen := make(map[string]struct{}, 20000)
			for i := 0; i < 20000; i++ {
				id, err := g.GenerateTraceID()
				if err != nil {
					t.Fatal(err)
				}
				if _, dup := seen[id]; dup {
					t.Fatalf("duplicate ID %q after %d IDs", id, i)
				}
				seen[id] = struct{}{}
			}
		})
	}
}

// UUIDv7 is chosen for its sort order: the generator (gofrs/uuid v5.5.0+)
// keeps a per-millisecond counter so sequential IDs strictly increase, even
// past 4096 IDs in one millisecond, where older versions wrapped around.
func TestUUIDv7IsStrictlyIncreasing(t *testing.T) {
	g := &TraceIDHeader{uuidGen: "7"}
	prev := ""
	for i := 0; i < 200000; i++ {
		id, err := g.GenerateTraceID()
		if err != nil {
			t.Fatal(err)
		}
		if id <= prev {
			t.Fatalf("UUIDv7 %q does not sort after the previous %q (after %d IDs)", id, prev, i)
		}
		prev = id
	}
}

func TestTraceIDPrefixAndSuffix(t *testing.T) {
	id, err := (&TraceIDHeader{uuidGen: "4", valuePrefix: "pre-", valueSuffix: "-suf"}).GenerateTraceID()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(id, "pre-") || !strings.HasSuffix(id, "-suf") {
		t.Fatalf("%q is missing its prefix or suffix", id)
	}
	mustBeUUID(t, strings.TrimSuffix(strings.TrimPrefix(id, "pre-"), "-suf"), '4')
}

// ULIDs share one monotonic entropy source, so sequential IDs sort in order
// even within the same millisecond, including under concurrent generation.
func TestULIDIsMonotonic(t *testing.T) {
	g := &TraceIDHeader{uuidGen: "L"}
	prev := ""
	for i := 0; i < 20000; i++ {
		id, err := g.GenerateTraceID()
		if err != nil {
			t.Fatal(err)
		}
		if id <= prev {
			t.Fatalf("ULID %q does not sort after the previous %q", id, prev)
		}
		prev = id
	}
	done := make(chan struct{})
	for w := 0; w < 8; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 2000; i++ {
				if _, err := g.GenerateTraceID(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for w := 0; w < 8; w++ {
		<-done
	}
}
