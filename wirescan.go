package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// scanner walks the JSON text of a body that [json.Valid] has accepted, handing
// each value to the decoder of its field as the bytes it sits in. It matches
// the keys of an object exactly, where encoding/json also matches them in any
// case, and it reads in place: nothing is copied or buffered, so decoding
// costs the strings it keeps and not a second copy of the body.
type scanner struct {
	data []byte
	pos  int
}

// openBody checks a body before its fields are read: it must be non-empty,
// UTF-8, one complete JSON value, and an object that starts without a byte
// order mark.
func openBody(body []byte) (*scanner, error) {
	if len(body) == 0 {
		return nil, errors.Join(errDecode, errors.New("empty body"))
	}
	if !utf8.Valid(body) {
		return nil, errors.Join(errDecode, errors.New("body isn't UTF-8"))
	}
	if !startsWithObject(body) {
		return nil, errors.Join(errDecode, errors.New("the body isn't a JSON object"))
	}
	if !json.Valid(body) {
		// The syntax error is found before any value is decoded.
		return nil, errors.Join(errDecode, json.Unmarshal(body, new(struct{})))
	}
	return &scanner{data: body}, nil
}

// startsWithObject reports whether the first byte after JSON whitespace opens
// an object.
func startsWithObject(body []byte) bool {
	for _, b := range body {
		switch b {
		case ' ', '\t', '\n', '\r':
		default:
			return b == '{'
		}
	}
	return false
}

// peek returns the first byte of the next value, or 0 at the end.
func (s *scanner) peek() byte {
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return s.data[s.pos]
		}
	}
	return 0
}

// stringEnd returns the index after the string that opens at start.
func stringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(data)
}

// raw consumes the next value, of any type, and returns its bytes.
func (s *scanner) raw() []byte {
	first := s.peek()
	start := s.pos
	switch first {
	case 0:
		return nil
	case '"':
		s.pos = stringEnd(s.data, start)
	case '{', '[':
		depth := 0
	scan:
		for s.pos < len(s.data) {
			switch s.data[s.pos] {
			case '"':
				s.pos = stringEnd(s.data, s.pos)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					s.pos++
					break scan
				}
			}
			s.pos++
		}
	default:
		for s.pos < len(s.data) {
			switch s.data[s.pos] {
			case ',', ']', '}', ' ', '\t', '\n', '\r':
				return s.data[start:s.pos]
			}
			s.pos++
		}
	}
	return s.data[start:s.pos]
}

// key consumes an object's key, unescaped.
func (s *scanner) key() []byte {
	raw := s.raw()
	if len(raw) < 2 {
		return nil
	}
	inner := raw[1 : len(raw)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		return inner
	}
	text, _ := stringLiteral(raw)
	return []byte(text)
}

// object consumes the object the scanner is at, and calls field with each key
// in turn. field must consume the key's value.
func (s *scanner) object(field func(key []byte)) {
	s.peek()
	s.pos++
	if s.peek() == '}' {
		s.pos++
		return
	}
	for {
		key := s.key()
		s.peek()
		s.pos++
		field(key)
		if s.peek() != ',' {
			s.pos++
			return
		}
		s.pos++
	}
}

// array consumes the array the scanner is at, and calls element for each item
// in turn. element must consume the item.
func (s *scanner) array(element func()) {
	s.peek()
	s.pos++
	if s.peek() == ']' {
		s.pos++
		return
	}
	for {
		element()
		if s.peek() != ',' {
			s.pos++
			return
		}
		s.pos++
	}
}

// lenient reads the next value into a lenient type, which never fails.
//
//nolint:ireturn // T is always one of the concrete lenient types.
func lenient[T any, P interface {
	*T
	json.Unmarshaler
}](s *scanner) T {
	var value T
	_ = P(&value).UnmarshalJSON(s.raw())
	return value
}

// texts reads a list of strings, a non-string item as the empty string; nil
// where the value isn't a list.
func (s *scanner) texts() []string {
	if s.peek() != '[' {
		s.raw()
		return nil
	}
	list := []string{}
	s.array(func() {
		text, _ := stringLiteral(s.raw())
		list = append(list, text)
	})
	return list
}

// integers reads a list of int32 integers; nil where the value isn't a list.
func (s *scanner) integers() []lenInt32 {
	if s.peek() != '[' {
		s.raw()
		return nil
	}
	list := []lenInt32{}
	s.array(func() { list = append(list, lenient[lenInt32](s)) })
	return list
}

// results reads a list of results; raws, when not nil, gets the JSON text of
// each item. A value that isn't a list, an item that
// isn't an object and a result that has such a list below it make the list
// bad, which a v1 webhook body refuses and the models don't mind.
func (s *scanner) results(raws *[][]byte) (list []wireResult, bad bool) {
	if raws != nil {
		*raws = nil
	}
	switch s.peek() {
	case 'n':
		s.raw()
		return nil, false
	case '[':
	default:
		s.raw()
		return nil, true
	}
	list = []wireResult{}
	if raws != nil {
		*raws = [][]byte{}
	}
	s.array(func() {
		list = append(list, wireResult{})
		if s.peek() != '{' {
			raw := s.raw()
			if raws != nil {
				*raws = append(*raws, raw)
			}
			bad = true
			return
		}
		start := s.pos
		item := &list[len(list)-1]
		s.result(item)
		if raws != nil {
			*raws = append(*raws, s.data[start:s.pos])
		}
		bad = bad || item.bad
	})
	return list, bad
}

// result reads one result.
func (s *scanner) result(r *wireResult) {
	s.object(func(key []byte) {
		switch string(key) {
		case "question":
			r.Question = lenient[optText](s)
		case "position":
			r.Position = s.integers()
		case "answer_excerpt":
			r.AnswerExcerpt = lenient[optText](s)
		case "answer_href":
			r.AnswerHref = lenient[optText](s)
		case "answer_page_title":
			r.AnswerPageTitle = lenient[optText](s)
		case "ai_overview":
			r.AiOverview = lenient[optBool](s)
		case "ai_overview_hrefs":
			r.AiOverviewHrefs = s.texts()
		case "ai_overview_page_titles":
			r.AiOverviewPageTitles = s.texts()
		case "results":
			r.Results, r.bad = s.results(nil)
		default:
			s.raw()
		}
	})
}

// queries reads a list of queries; bad is as for results.
func (s *scanner) queries() (list []wireQuery, bad bool) {
	if s.peek() != '[' {
		s.raw()
		return nil, true
	}
	list = []wireQuery{}
	s.array(func() {
		list = append(list, wireQuery{})
		if s.peek() != '{' {
			s.raw()
			bad = true
			return
		}
		item := &list[len(list)-1]
		s.query(item)
		bad = bad || item.bad
	})
	return list, bad
}

// query reads one query.
func (s *scanner) query(q *wireQuery) {
	s.object(func(key []byte) {
		switch string(key) {
		case "term":
			q.Term = lenient[optText](s)
		case "status":
			q.Status = lenient[optText](s)
		case "language_fallback":
			q.LanguageFallback = lenient[optBool](s)
		case "region_fallback":
			q.RegionFallback = lenient[optBool](s)
		case "results":
			q.Results, q.bad = s.results(&q.raws)
		default:
			s.raw()
		}
	})
}

// baseField reads a key that a search and a history item share, and reports
// whether it was one.
func (s *scanner) baseField(w *wireSearchBase, key []byte) bool {
	switch string(key) {
	case "id":
		w.ID = lenient[optText](s)
	case "language":
		w.Language = lenient[optText](s)
	case "region":
		w.Region = lenient[optText](s)
	case "latitude":
		w.Latitude = lenient[optFloat](s)
	case "longitude":
		w.Longitude = lenient[optFloat](s)
	case "status":
		w.Status = lenient[optText](s)
	case "deleted":
		w.Deleted = lenient[optBool](s)
	case "depth":
		w.Depth = lenient[lenInt32](s)
	case "cached":
		w.Cached = lenient[optBool](s)
	case "created_at":
		w.CreatedAt = lenient[lenTime](s)
	case "updated_at":
		w.UpdatedAt = lenient[lenTime](s)
	case "cached_at":
		w.CachedAt = lenient[lenTime](s)
	default:
		return false
	}
	return true
}

// searchField reads a key of a search, and reports whether it was one.
func (s *scanner) searchField(w *wireSearch, key []byte) bool {
	if s.baseField(&w.wireSearchBase, key) {
		return true
	}
	if string(key) != "queries" {
		return false
	}
	w.Queries, w.QueriesSent, w.bad = nil, false, false
	if s.peek() == 'n' {
		s.raw()
		return true
	}
	w.QueriesSent = true
	w.Queries, w.bad = s.queries()
	return true
}

// search reads a search.
func (s *scanner) search(w *wireSearch) {
	s.object(func(key []byte) {
		if !s.searchField(w, key) {
			s.raw()
		}
	})
}

// summary reads a history item.
func (s *scanner) summary(w *wireSummary) {
	s.object(func(key []byte) {
		switch {
		case string(key) == "terms":
			w.Terms = s.texts()
		case !s.baseField(&w.wireSearchBase, key):
			s.raw()
		}
	})
}

// page reads a page of the history.
func (s *scanner) page(w *wirePage) {
	s.object(func(key []byte) {
		switch string(key) {
		case "results":
			w.Results = nil
			if s.peek() != '[' {
				s.raw()
				return
			}
			w.Results = []wireSummary{}
			s.array(func() {
				w.Results = append(w.Results, wireSummary{})
				if s.peek() != '{' {
					s.raw()
					return
				}
				s.summary(&w.Results[len(w.Results)-1])
			})
		case "total":
			w.Total = lenient[lenInt](s)
		case "page":
			w.Page = lenient[lenInt](s)
		default:
			s.raw()
		}
	})
}

// account reads the account.
func (s *scanner) account(w *wireAccount) {
	s.object(func(key []byte) {
		switch string(key) {
		case "id":
			w.ID = lenient[optText](s)
		case "name":
			w.Name = lenient[optText](s)
		case "email":
			w.Email = lenient[optText](s)
		case "plan_type":
			w.PlanType = lenient[optText](s)
		case "credits":
			w.Credits = lenient[lenInt](s)
		case "web_credits":
			w.WebCredits = lenient[lenInt](s)
		case "api_credits":
			w.APICredits = lenient[lenInt](s)
		case "credits_reset_at":
			w.CreditsResetAt = lenient[lenTime](s)
		case "registered_at":
			w.RegisteredAt = lenient[lenTime](s)
		default:
			s.raw()
		}
	})
}

// webhook reads a webhook body: the search and the envelope's fields.
func (s *scanner) webhook(w *wireWebhook) {
	s.object(func(key []byte) {
		switch string(key) {
		case "event_id":
			w.EventID = lenient[presentText](s)
		case "event_type":
			w.EventType = lenient[optText](s)
		case "environment":
			w.Environment = lenient[optText](s)
		default:
			if !s.searchField(&w.wireSearch, key) {
				s.raw()
			}
		}
	})
}
