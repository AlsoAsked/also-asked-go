package alsoasked

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strconv"
)

// errWebhookBody is an authentic webhook body that can't be decoded.
var errWebhookBody = errors.New("alsoasked: the webhook body can't be decoded")

// digest is the SHA-256 of the canonical form of a result's whole subtree.
type digest = [sha256.Size]byte

// maxExactInteger is the largest integer a float holds exactly.
const maxExactInteger = 1 << 53

// appendText appends a length-prefixed text to the canonical form.
func appendText(arena, text []byte) []byte {
	arena = binary.AppendUvarint(arena, uint64(len(text)))
	return append(arena, text...)
}

// canonicalNumber appends a number by its value, not its spelling: an integer
// as digits, anything else as the shortest float that reads back the same.
func canonicalNumber(arena, raw []byte) []byte {
	if len(raw) <= 15 {
		n, plain := 0, true
		for _, c := range raw {
			if c < '0' || c > '9' {
				plain = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if plain {
			return strconv.AppendInt(arena, int64(n), 10)
		}
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	switch {
	case err != nil || math.IsInf(f, 0) || math.IsNaN(f):
		return appendText(arena, raw)
	case f == 0 && math.Signbit(f):
		return append(arena, "-0"...)
	case f == math.Trunc(f) && math.Abs(f) < maxExactInteger:
		return strconv.AppendInt(arena, int64(f), 10)
	}
	return strconv.AppendFloat(arena, f, 'g', -1, 64)
}

// canonicalValue appends the canonical form of the next value to the arena:
// object keys sorted, a repeated key keeping its last value, numbers by their
// value. Two values have the same form when they are equal as JSON, unknown
// fields included.
func (s *scanner) canonicalValue(arena []byte) []byte {
	switch s.peek() {
	case '{':
		return s.canonicalObject(arena, nil, nil)
	case '[':
		arena = append(arena, '[')
		s.array(func() {
			arena = s.canonicalValue(arena)
			arena = append(arena, ',')
		})
		return append(arena, ']')
	case '"':
		raw := s.raw()
		if bytes.IndexByte(raw, '\\') < 0 {
			return appendText(append(arena, 's'), raw[1:len(raw)-1])
		}
		text, _ := stringLiteral(raw)
		return appendText(append(arena, 's'), []byte(text))
	}
	raw := s.raw()
	if len(raw) > 0 && (raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9')) {
		return canonicalNumber(append(arena, 'n'), raw)
	}
	return append(arena, raw...)
}

// canonicalObject appends the canonical form of the next object. For a result
// (below not nil) the items of its results are not written out: each is
// replaced by its digest, which is appended to below, with those of the
// results under it, and its size is added to size. The members are written to
// the arena as they are read, then once more in order, and the first copy is
// dropped.
func (s *scanner) canonicalObject(arena []byte, below *[]digest, size *int) []byte {
	type member struct {
		key        []byte
		start, end int
	}
	var storage [12]member
	members := storage[:0]
	mark := len(arena)
	s.object(func(key []byte) {
		start := len(arena)
		if below != nil && string(key) == "results" {
			arena = s.canonicalResults(arena, below, size)
		} else {
			arena = s.canonicalValue(arena)
		}
		members = append(members, member{key, start, len(arena)})
	})
	slices.SortStableFunc(members, func(a, b member) int { return bytes.Compare(a.key, b.key) })
	written := len(arena)
	arena = append(arena, '{')
	for i, m := range members {
		if i+1 < len(members) && bytes.Equal(members[i+1].key, m.key) {
			continue
		}
		arena = appendText(arena, m.key)
		arena = append(arena, arena[m.start:m.end]...)
		arena = append(arena, ',')
	}
	arena = append(arena, '}')
	return arena[:mark+copy(arena[mark:], arena[written:])]
}

// canonicalResults is canonicalObject's form for the results of a result: a
// list of objects, or null, as a v1 body that is normalised has checked.
func (s *scanner) canonicalResults(arena []byte, below *[]digest, size *int) []byte {
	if s.peek() != '[' {
		return s.canonicalValue(arena)
	}
	arena = append(arena, '[')
	s.array(func() {
		var sum digest
		var count int
		sum, count, arena = s.resultDigest(arena, below)
		*below = append(*below, sum)
		*size += count
		arena = append(arena, sum[:]...)
		arena = append(arena, ',')
	})
	return append(arena, ']')
}

// resultDigest reads the result at the scanner and returns the digest and
// size of its subtree, itself counted; the digest of every result below it is
// appended to below. The arena is given back as it was.
func (s *scanner) resultDigest(arena []byte, below *[]digest) (sum digest, size int, _ []byte) {
	mark := len(arena)
	size = 1
	arena = s.canonicalObject(arena, below, &size)
	return sha256.Sum256(arena[mark:]), size, arena[:mark]
}

// v1Kept reports which of a query's top-level results are real. A live v1
// body lists every child result again at the top level, with its own subtree;
// a sandbox one doesn't, so copies are removed only when present, by multiset
// subtraction. The top-level results are taken from the largest subtree down,
// and among equal sizes from the last listed back: one whose whole subtree
// equals a strict descendant that a kept root still owes is a copy, which pays
// that one occurrence; any other is a root, which owes each of its strict
// descendants once.
func v1Kept(raws [][]byte) []bool {
	type entry struct {
		index int
		size  int
		sum   digest
		below []digest
	}
	order := make([]entry, len(raws))
	arena := make([]byte, 0, 4096)
	for i, raw := range raws {
		order[i].index = i
		scan := scanner{data: raw}
		order[i].sum, order[i].size, arena = scan.resultDigest(arena, &order[i].below)
	}
	slices.SortFunc(order, func(a, b entry) int {
		return cmp.Or(cmp.Compare(b.size, a.size), cmp.Compare(b.index, a.index))
	})
	owed := make(map[digest]int)
	kept := make([]bool, len(raws))
	for i := range kept {
		kept[i] = true
	}
	for _, e := range order {
		if owed[e.sum] > 0 {
			owed[e.sum]--
			kept[e.index] = false
			continue
		}
		for _, d := range e.below {
			owed[d]++
		}
	}
	return kept
}

// mapRebuilt maps results with positions rebuilt from the tree: the kept
// results of the top level, numbered from 1, and every result below them. kept
// is nil for a level where all are kept.
func mapRebuilt(wire []wireResult, kept []bool, parent []int) []Result {
	out := make([]Result, 0, len(wire))
	for i := range wire {
		if len(kept) != 0 && !kept[i] {
			continue
		}
		position := append(append(make([]int, 0, len(parent)+1), parent...), len(out)+1)
		out = append(out, mapResult(&wire[i], position, mapRebuilt(wire[i].Results, nil, position)))
	}
	return out
}

// v1Queries maps the queries of a v1 body: each query's status comes from its
// results (v1 can't tell error from no_results, so a query without results
// has no status), and positions are rebuilt.
func v1Queries(wire []wireQuery) []Query {
	out := make([]Query, len(wire))
	for i := range wire {
		w := &wire[i]
		results := mapRebuilt(w.Results, v1Kept(w.raws), nil)
		out[i] = Query{
			Term:             w.Term.s,
			LanguageFallback: w.LanguageFallback.ptr(),
			RegionFallback:   w.RegionFallback.ptr(),
			Results:          results,
		}
		if len(results) > 0 {
			out[i].Status = "success"
		}
	}
	return out
}

// v1Normalised returns the queries of a v1 body, which has no event_id, and
// whether the body sent them. The queries are kept whenever the search's
// status is success, the one status the server lists v1 queries for; for any
// other status they are null when the wire's are null and empty otherwise, so
// IsComplete reads the same as for the v1.1 body. A body whose queries or
// results aren't lists of objects can't be normalised.
func v1Normalised(wire *wireWebhook) (queries []Query, sent bool, err error) {
	switch {
	case wire.bad:
		return nil, false, errWebhookBody
	case wire.Status.ok && wire.Status.s == "success":
		return v1Queries(wire.Queries), true, nil
	case wire.QueriesSent:
		return []Query{}, true, nil
	}
	return []Query{}, false, nil
}
