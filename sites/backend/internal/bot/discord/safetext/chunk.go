package safetext

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// ChunkLine is one line of a message and the users it may ping.
type ChunkLine struct {
	Text SafeText
	// MentionUserIDs is who this line may ping. Only those whose mention lands in a
	// chunk count.
	MentionUserIDs []string
}

// Chunk is one message of a ChunkMessages result.
type Chunk struct {
	Content        SafeText
	MentionUserIDs []string
}

// ChunkLimits are the limits of a message. A zero field means Discord's own: LimitContent
// and LimitMentionedUsers.
type ChunkLimits struct{ MaxLength, MaxMentions int }

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isStyle(b byte) bool { return strings.IndexByte("tTdDfFR", b) >= 0 }

// atomLength is ATOM at the start of s, or 0 when there is none. A mention, a timestamp,
// a link or an escaped character must stay whole:
//
//	<[@#][0-9]+> | <t:-?[0-9]+:[tTdDfFR]> | https://[^\s<]+ | \ then any character
func atomLength(s string) int {
	switch s[0] {
	case '<':
		if len(s) > 1 && (s[1] == '@' || s[1] == '#') {
			j := 2
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			if j > 2 && j < len(s) && s[j] == '>' {
				return j + 1
			}
		}
		if strings.HasPrefix(s, "<t:") {
			j := 3
			if j < len(s) && s[j] == '-' {
				j++
			}
			digits := j
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			if j > digits && j+2 < len(s) && s[j] == ':' && isStyle(s[j+1]) && s[j+2] == '>' {
				return j + 3
			}
		}
	case 'h':
		const prefix = "https://"
		if !strings.HasPrefix(s, prefix) {
			return 0
		}
		j := len(prefix)
		for j < len(s) {
			r, width := utf8.DecodeRuneInString(s[j:])
			if isJSSpace(r) || r == '<' {
				break
			}
			j += width
		}
		if j > len(prefix) {
			return j
		}
	case '\\':
		if len(s) > 1 {
			_, width := utf8.DecodeRuneInString(s[1:])
			return 1 + width
		}
	}
	return 0
}

// atoms splits text into pieces that must not be divided: the ATOM matches, and the
// graphemes between them.
func atoms(text string) []string {
	var result []string
	end := 0
	for i := 0; i < len(text); {
		length := atomLength(text[i:])
		if length == 0 {
			_, width := utf8.DecodeRuneInString(text[i:])
			i += width
			continue
		}
		result = appendGraphemes(result, text[end:i])
		result = append(result, text[i:i+length])
		i += length
		end = i
	}
	return appendGraphemes(result, text[end:])
}

// userMentionID is the ID of a piece that is exactly <@id>, or "".
func userMentionID(piece string) string {
	id, ok := strings.CutPrefix(piece, "<@")
	if !ok {
		return ""
	}
	id, ok = strings.CutSuffix(id, ">")
	if !ok || id == "" {
		return ""
	}
	for i := 0; i < len(id); i++ {
		if !isDigit(id[i]) {
			return ""
		}
	}
	return id
}

// usersShownIn lists, in order of first appearance, the allowed users whose mention is
// one of the pieces.
func usersShownIn(pieces []string, allowed map[string]struct{}) []string {
	var users []string
	seen := map[string]struct{}{}
	for _, piece := range pieces {
		id := userMentionID(piece)
		if id == "" {
			continue
		}
		if _, ok := allowed[id]; !ok {
			continue
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			users = append(users, id)
		}
	}
	return users
}

// unionUsers is a then those of b that a lacks.
func unionUsers(a, b []string) []string {
	out := slices.Clone(a)
	for _, id := range b {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func toChunk(text string, users []string) []Chunk {
	trimmed := trimJS(text)
	if trimmed == "" {
		return nil
	}
	return []Chunk{{Content: SafeText{trimmed}, MentionUserIDs: append([]string{}, users...)}}
}

// neutraliseLineStart escapes a marker that starts a line. The start of a chunk is the
// start of a line, where these have a meaning that they do not have in the middle of the
// line they were split from. LINE_START is
//
//	^(#{1,3}|-#|[-*+]|>{1,3}|\d+\.)(?= )
func neutraliseLineStart(text string) string {
	n := markerLength(text)
	if n == 0 {
		return text
	}
	marker := text[:n]
	// A backslash before a digit is shown literally, so a list number escapes its full
	// stop instead.
	if strings.HasSuffix(marker, ".") {
		return marker[:n-1] + `\.` + text[n:]
	}
	return `\` + text
}

func markerLength(text string) int {
	runOf := func(c byte) int {
		n := 0
		for n < len(text) && text[n] == c {
			n++
		}
		return n
	}
	spaceAfter := func(n int) bool { return n < len(text) && text[n] == ' ' }
	if n := runOf('#'); n >= 1 && n <= 3 && spaceAfter(n) {
		return n
	}
	if strings.HasPrefix(text, "-#") && spaceAfter(2) {
		return 2
	}
	if len(text) > 0 && strings.IndexByte("-*+", text[0]) >= 0 && spaceAfter(1) {
		return 1
	}
	if n := runOf('>'); n >= 1 && n <= 3 && spaceAfter(n) {
		return n
	}
	n := 0
	for n < len(text) && isDigit(text[n]) {
		n++
	}
	if n > 0 && n < len(text) && text[n] == '.' && spaceAfter(n+1) {
		return n + 1
	}
	return 0
}

type resolvedLimits struct{ maxLength, maxMentions int }

// splitLine splits one line, at the last space in each chunk where there is one. The
// chunk being built is always a run of consecutive pieces, so it is kept as a range of
// them, with its length and the users it shows counted as pieces join.
func splitLine(pieces []string, allowed map[string]struct{}, limits resolvedLimits) ([]Chunk, error) {
	// ends[i] is the length of pieces[:i], and shown[i] the allowed user that pieces[i]
	// mentions, if any.
	ends := make([]int, len(pieces)+1)
	shown := make([]string, len(pieces))
	for i, piece := range pieces {
		ends[i+1] = ends[i] + TextLength(piece)
		if id := userMentionID(piece); id != "" {
			if _, ok := allowed[id]; ok {
				shown[i] = id
			}
		}
	}

	var chunks []Chunk
	start := 0                      // the chunk is pieces[start:end]
	counts := map[string]int{}      // how many times each user is shown in it
	restart := func(from, to int) { // the chunk becomes pieces[from:to]
		start = from
		clear(counts)
		for _, id := range shown[from:to] {
			if id != "" {
				counts[id]++
			}
		}
	}
	fits := func(end int) bool {
		// A continuation keeps a character spare for neutraliseLineStart.
		spare := 0
		if len(chunks) > 0 {
			spare = 1
		}
		return ends[end]-ends[start] <= limits.maxLength-spare && len(counts) <= limits.maxMentions
	}
	emit := func(from, to int) {
		text := trimJS(strings.Join(pieces[from:to], ""))
		if len(chunks) > 0 {
			text = neutraliseLineStart(text)
		}
		chunks = append(chunks, toChunk(text, usersShownIn(pieces[from:to], allowed))...)
	}

	for i, piece := range pieces {
		if !IsWithinLimit(piece, limits.maxLength) {
			return nil, newError("One character is longer than the limit")
		}
		end := i + 1
		if shown[i] != "" {
			counts[shown[i]]++
		}
		if fits(end) {
			continue
		}
		held := pieces[start:i]
		// A space early in the chunk would leave a short message, and each message counts
		// against a run's cap, so only one in the second half is worth splitting at.
		keep := len(held)
		if space := lastIndex(held, " "); space > 0 && (ends[start+space]-ends[start])*2 >= ends[i]-ends[start] {
			keep = space + 1
		}
		emit(start, start+keep)
		restart(start+keep, end)
		if !fits(end) {
			emit(start, i)
			restart(i, end)
		}
	}
	emit(start, len(pieces))
	return chunks, nil
}

func lastIndex(list []string, s string) int {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i] == s {
			return i
		}
	}
	return -1
}

// ChunkMessages packs lines into as many messages as they need, within the length and
// mention limits. A line stays whole when it fits in one message, and otherwise is split
// at a space in the second half of a message where there is one, never inside a mention,
// a link, an escape or a character. A user is listed only on the chunk that shows their
// mention, and a user named but not shown is pinged by no chunk.
func ChunkMessages(lines []ChunkLine, limits ChunkLimits) ([]Chunk, error) {
	resolved := resolvedLimits{maxLength: limits.MaxLength, maxMentions: limits.MaxMentions}
	if resolved.maxLength == 0 {
		resolved.maxLength = LimitContent
	}
	if resolved.maxMentions == 0 {
		resolved.maxMentions = LimitMentionedUsers
	}
	fits := func(text string, users []string) bool {
		return IsWithinLimit(text, resolved.maxLength) && len(users) <= resolved.maxMentions
	}

	var chunks []Chunk
	text := ""
	var users []string
	flush := func() {
		chunks = append(chunks, toChunk(text, users)...)
		text, users = "", nil
	}

	for _, line := range lines {
		whole := line.Text.safe
		allowed := make(map[string]struct{}, len(line.MentionUserIDs))
		for _, id := range line.MentionUserIDs {
			allowed[id] = struct{}{}
		}
		pieces := atoms(whole)
		lineUsers := usersShownIn(pieces, allowed)

		if !fits(whole, lineUsers) {
			flush()
			split, err := splitLine(pieces, allowed, resolved)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, split...)
			continue
		}
		joined := whole
		if text != "" {
			joined = text + "\n" + whole
		}
		joinedUsers := unionUsers(users, lineUsers)
		if fits(joined, joinedUsers) {
			text, users = joined, joinedUsers
		} else {
			flush()
			text, users = whole, lineUsers
		}
	}
	flush()
	return chunks, nil
}
