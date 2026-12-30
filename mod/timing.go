package mod

import (
	"slices"

	"github.com/samuel/gomod/mixer"
)

const (
	// soundtrackerSamples is the number of instruments in Soundtracker files.
	soundtrackerSamples = 15
	// maxStarTrekkerSpeed is StarTrekker's highest speed.
	maxStarTrekkerSpeed = 31
	// vblankMinSeconds is the length from which a song with low tempos may be meant for vblank
	// timing.
	vblankMinSeconds = 8 * 60
	// maxSongSeconds limits how much of a song is run to measure its length.
	maxSongSeconds = 60 * 60
)

func isStarTrekker(tag string) bool {
	return tag == "FLT4" || tag == "FLT8" || tag == "EXO4" || tag == "EXO8"
}

// fxxCommand applies the Fxx command.
func (player *Player) fxxCommand(p int) {
	vblank := player.timing == mixer.TimingVBlank
	if vblank {
		switch {
		case len(player.mod.Instruments) == soundtrackerSamples:
			p &= 0xf
		case isStarTrekker(player.mod.Type):
			p = min(p, maxStarTrekkerSpeed)
		}
	}
	switch {
	case p == 0:
		player.stop = !vblank
	case p < 32 || vblank:
		player.speed = p
		player.tick = 0
	default:
		player.setTempo(float64(p))
	}
}

// initialTempo returns the tempo at the start of the song. Soundtracker files store one in place of
// the restart position. The usual value of 120 means 50 ticks per second, and others set a timer
// that counts (240-value)*122 cycles of the PAL Amiga's 709379 Hz clock.
func initialTempo(mod *Mod) float64 {
	v := mod.RestartPosition
	if len(mod.Instruments) != soundtrackerSamples || v < 1 || v > 220 || v == 120 {
		return DefaultBPM
	}
	return 709379 * 2.5 / float64((240-v)*122)
}

// detectTiming returns the timing that the file was most likely written for. Nothing in the file
// says so directly, and the rules follow OpenMPT.
func (player *Player) detectTiming() mixer.Timing {
	mod := player.mod
	if len(mod.Instruments) == soundtrackerSamples || isStarTrekker(mod.Type) {
		return mixer.TimingVBlank
	}
	switch mod.Type {
	case "M&K!", "FEST", "N.T.":
		return mixer.TimingVBlank
	case "M.K.":
		if looksLikeNoiseTracker(mod) {
			return mixer.TimingVBlank
		}
	case "M!K!":
	default:
		return mixer.TimingCIA
	}
	if !hasAmbiguousTempo(mod) {
		return mixer.TimingCIA
	}
	// A long song with low tempos gets much shorter when they are speeds.
	seconds := player.songSeconds(mixer.TimingCIA, maxSongSeconds)
	if seconds >= vblankMinSeconds && player.songSeconds(mixer.TimingVBlank, seconds) < seconds {
		return mixer.TimingVBlank
	}
	return mixer.TimingCIA
}

// hasLongSamples reports whether an instrument is longer than 64 KB, which needs a newer tracker.
func hasLongSamples(mod *Mod) bool {
	return slices.ContainsFunc(mod.Instruments, func(inst *Instrument) bool {
		return inst.Length > 0xffff*mod.Upsampling
	})
}

// looksLikeNoiseTracker reports whether the song only uses what NoiseTracker supports.
func looksLikeNoiseTracker(mod *Mod) bool {
	if hasLongSamples(mod) {
		return false
	}
	for _, inst := range mod.Instruments {
		if inst.Length == 0 && inst.Volume == 64 {
			return false
		}
	}
	for _, pattern := range mod.Patterns {
		breaks := 0
		for _, row := range pattern {
			for _, n := range row {
				if n.Period != 0 && (n.Period < ptPeriods.min || n.Period > ptPeriods.max) {
					return false
				}
				switch n.EffectCmd {
				case fxTremolo, fxSetPanningPosition, fxSetSampleOffset:
					return false
				case fxExtendedEffects:
					if n.EffectData > 1 {
						return false
					}
				case fxSetSpeed:
					if n.EffectData >= 32 {
						return false
					}
				case fxPatternBreak:
					if breaks++; breaks > 1 {
						return false
					}
				}
			}
		}
	}
	return true
}

// hasAmbiguousTempo reports whether the song has Fxx parameters that could be a tempo or a speed, and
// nothing that shows it was written for CIA timing.
func hasAmbiguousTempo(mod *Mod) bool {
	if hasLongSamples(mod) {
		return false
	}
	ambiguous := false
	for _, pattern := range mod.Patterns {
		for _, row := range pattern {
			speed, tempo := false, false
			for _, n := range row {
				if n.EffectCmd != fxSetSpeed || n.EffectData == 0 {
					continue
				}
				if n.EffectData < 32 {
					speed = true
					continue
				}
				tempo = true
				ambiguous = ambiguous || n.EffectData < 100
			}
			if speed && tempo {
				return false
			}
		}
	}
	return ambiguous
}

// songSeconds returns how long the song plays with the timing, up to limit. It leaves the player at
// the end of the song.
func (player *Player) songSeconds(timing mixer.Timing, limit float64) float64 {
	player.timing = timing
	player.reset()
	player.seeking = true
	defer func() { player.seeking = false }()
	var seconds float64
	for seconds < limit && player.Tick() == nil {
		seconds += 2.5 / player.bpm
	}
	return seconds
}
