package learner

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"skillvector/internal/plan"
	"skillvector/internal/skills"
)

// Heard is one skill understood from a free-text description. It is a
// reading, not a fact: the learner sees it and can correct it.
type Heard struct {
	Skill skills.ID    `json:"id"`
	Name  string       `json:"name"`
	Level skills.Level `json:"-"`
	Label string       `json:"level"`
	Years float64      `json:"years"`
}

var (
	sentenceEnd = regexp.MustCompile(`[.!?]+\s+|\n+`)
	clauseBreak = regexp.MustCompile(`[,;]`)
	andBreak    = regexp.MustCompile(`\s+(?:and|but|plus)\s+|\s&\s`)
	yearsRe     = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*\+?\s*(years?|yrs?|y|months?|mos?)\b`)
	roleRe      = regexp.MustCompile(`(?i)\b(?:(?:senior|junior|lead|staff|principal)\s+)?(?:[a-z.+#]+\s+){0,2}(?:developer|engineer|architect|analyst|designer|tester)\b`)
)

// levelWords are how people grade themselves in a sentence.
var levelWords = map[string]skills.Level{
	"expert": skills.Expert, "senior": skills.Expert, "principal": skills.Expert, "staff": skills.Expert, "mastered": skills.Expert,
	"proficient": skills.Proficient, "strong": skills.Proficient, "solid": skills.Proficient, "advanced": skills.Proficient,
	"daily": skills.Proficient, "production": skills.Proficient, "professionally": skills.Proficient, "comfortable": skills.Proficient,
	"working": skills.Working, "intermediate": skills.Working, "decent": skills.Working,
	"some": skills.Aware, "basic": skills.Aware, "basics": skills.Aware, "bit": skills.Aware, "little": skills.Aware,
	"learning": skills.Aware, "beginner": skills.Aware, "familiar": skills.Aware, "dabbled": skills.Aware, "tried": skills.Aware,
}

// everyday are skill names and aliases that are also ordinary English words.
// They only count as a skill when written with a capital letter.
var everyday = map[string]bool{"go": true, "next": true, "rest": true, "express": true, "nest": true, "design": true, "mobile": true}

// typicalYears stands in when a level is stated without a duration, so the
// experience cap does not silently lower what the learner just said.
var typicalYears = [...]float64{skills.Aware: 0.3, skills.Working: 1, skills.Proficient: 2, skills.Expert: 4}

// Listen reads skills, levels and years out of a sentence such as "8 years
// of Python and Django, a bit of Docker". It only recognises names and
// aliases from the graph and never invents a skill. The second result is a
// job title if the text contains one.
func Listen(g *skills.Graph, text string) ([]Heard, string) {
	best := map[skills.ID]Heard{}
	for _, sentence := range sentenceEnd.Split(text, -1) {
		var level skills.Level // carried from phrase to phrase: "8 years of Python, Django"
		var years float64
		for _, phrase := range phrases(sentence) {
			words := strings.Fields(phrase)
			if l, y := grade(phrase); l != skills.None || y >= 0 {
				level, years = l, y
				switch {
				case l == skills.None: // only a duration: trust it up to Proficient
					level = min(plan.ExperienceCap(y), skills.Proficient)
				case y < 0:
					years = typicalYears[l]
				}
			}
			for i := 0; i < len(words); {
				id, n := match(g, words[i:])
				if n == 0 {
					i++
					continue
				}
				i += n
				h := Heard{Skill: id, Name: g.Name(id), Level: level, Years: years}
				if h.Level == skills.None {
					h.Level, h.Years = skills.Working, typicalYears[skills.Working]
				}
				if old := best[id]; h.Level > old.Level || h.Level == old.Level && h.Years > old.Years {
					h.Label = h.Level.String()
					best[id] = h
				}
			}
		}
	}
	out := make([]Heard, 0, len(best))
	for _, h := range best {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level > out[j].Level
		}
		return out[i].Name < out[j].Name
	})
	return out, strings.TrimSpace(roleRe.FindString(text))
}

// grade returns the level word and duration a phrase states about itself:
// None and -1 when it states neither.
func grade(phrase string) (skills.Level, float64) {
	level, years := skills.None, -1.0
	if m := yearsRe.FindStringSubmatch(phrase); m != nil {
		years, _ = strconv.ParseFloat(m[1], 64)
		if strings.HasPrefix(strings.ToLower(m[2]), "mo") {
			years /= 12
		}
	}
	for _, w := range strings.Fields(phrase) {
		if l, ok := levelWords[strings.ToLower(strings.Trim(w, `"'(),.`))]; ok {
			level = max(level, l)
		}
	}
	return level, years
}

// phrases cuts a sentence where the grading changes. Commas always cut. "and"
// only cuts when what follows grades itself, so "8 years of Python and
// Django" stays whole and "Python and a bit of Docker" does not.
// ponytail: word-order heuristics, not a parser; the learner confirms the
// result on screen. Swap for an LLM extraction with this as the fallback if
// free text becomes the main way in.
func phrases(sentence string) []string {
	var out []string
	for _, clause := range clauseBreak.Split(sentence, -1) {
		// A grade at the very end covers everything before it:
		// "PostgreSQL and REST APIs daily".
		if words := strings.Fields(clause); len(words) > 0 {
			if l, y := grade(words[len(words)-1]); l != skills.None || y >= 0 || yearsRe.MatchString(strings.Join(words[max(len(words)-2, 0):], " ")) {
				out = append(out, clause)
				continue
			}
		}
		for i, piece := range andBreak.Split(clause, -1) {
			if l, y := grade(piece); i > 0 && l == skills.None && y < 0 {
				out[len(out)-1] += " " + piece
				continue
			}
			out = append(out, piece)
		}
	}
	return out
}

// match finds the longest skill name at the start of words, up to three
// words long, also trying a plural ("REST APIs").
func match(g *skills.Graph, words []string) (skills.ID, int) {
	for n := min(3, len(words)); n > 0; n-- {
		name := strings.Trim(strings.Join(words[:n], " "), `"'()[]:!?`)
		name = strings.TrimRight(name, ".,")
		if n == 1 && everyday[strings.ToLower(name)] && name == strings.ToLower(name) {
			continue
		}
		if id, ok := g.Resolve(name); ok && skills.Normalize(name) != "" {
			return id, n
		}
		if single := strings.TrimSuffix(name, "s"); len(single) > 2 && single != name {
			if id, ok := g.Resolve(single); ok {
				return id, n
			}
		}
	}
	return 0, 0
}

// Hear applies what Listen understood to the profile. Skills already on the
// profile are updated; nothing is removed.
func (s *State) Hear(g *skills.Graph, text string) ([]Heard, error) {
	if len(text) > 2000 {
		return nil, invalid("keep the description under 2000 characters")
	}
	heard, role := Listen(g, text)
	if len(heard) == 0 {
		return nil, invalid("no skill from the graph was recognised in that. Try naming technologies, for example \"5 years of Java and some Docker\"")
	}
	for _, h := range heard {
		if err := s.SetClaim(h.Skill, h.Level, h.Years); err != nil {
			return nil, err
		}
	}
	if s.Role == "" && len(role) <= 80 {
		s.Role = role
	}
	return heard, nil
}
