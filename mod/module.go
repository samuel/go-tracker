package mod

import (
	"fmt"
	"slices"

	"github.com/samuel/gomod/internal/text"
	"github.com/samuel/gomod/mixer"
)

// Format returns "MOD" followed by the format tag, such as "MOD M.K.". Soundtracker files have
// no tag.
func (m *Mod) Format() string {
	if _, ok := layoutForTag(m.Type); !ok {
		return "MOD"
	}
	return "MOD " + m.Type
}

func (m *Mod) Title() string { return text.Latin1(m.Name) }

func (m *Mod) Channels() int { return m.ChannelCount }

func (m *Mod) InstrumentNames() []string {
	names := make([]string, len(m.Instruments))
	for i, inst := range m.Instruments {
		names[i] = text.Latin1(inst.Name)
	}
	return names
}

func (m *Mod) PatternCount() int { return len(m.Patterns) }

func (m *Mod) OrderCount() int { return len(m.PatternTable) }

// EffectsUsed returns the effects in the patterns, sorted: the command as a hex digit, or E
// followed by the subcommand for extended effects. An arpeggio needs a nonzero parameter.
func (m *Mod) EffectsUsed() []string {
	var seen [0x20]bool
	for _, rows := range m.Patterns {
		for _, channels := range rows {
			for _, note := range channels {
				cmd := note.EffectCmd & 0xf
				if cmd == 0 && note.EffectData == 0 {
					continue
				}
				if cmd == fxExtendedEffects {
					seen[0x10|(note.EffectData>>4)&0xf] = true
				} else {
					seen[cmd] = true
				}
			}
		}
	}
	var effects []string
	for i, ok := range seen {
		switch {
		case !ok:
		case i < 0x10:
			effects = append(effects, fmt.Sprintf("%X", i))
		default:
			effects = append(effects, fmt.Sprintf("E%X", i&0xf))
		}
	}
	slices.Sort(effects)
	return effects
}

// NewPlayer returns a player for the song. It is NewPlayer for callers that only know the
// mixer.Player interface.
func (m *Mod) NewPlayer(outputSampleRate int, opts *mixer.PlayerOptions) (mixer.Player, error) {
	p, err := NewPlayer(m, outputSampleRate, opts)
	if err != nil {
		return nil, err
	}
	return p, nil
}
