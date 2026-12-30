package mod

// periodTable holds the periods that a tracker can play: how notes are finetuned, and the limits
// for slides.
type periodTable struct {
	// periods has rowLen entries for each finetune (0 to 7, then -8 to -1): the notes from low to
	// high, then what an arpeggio reads past the last note.
	periods  []int
	rowLen   int
	notes    int
	min, max int
	// quirks follows ProTracker where a note or slide leaves the table.
	quirks bool
}

// ptPeriods is ProTracker's table as laid out in memory: 36 notes and a 0 for each finetune,
// followed by the bytes that ProTracker reads when an arpeggio runs past the end of the table.
var ptPeriods = func() *periodTable {
	t := &periodTable{rowLen: 37, notes: 36, min: 113, max: 856, quirks: true}
	for _, row := range ptPeriodTable {
		t.periods = append(t.periods, row[:]...)
		t.periods = append(t.periods, 0)
	}
	t.periods = append(t.periods, 774, 1800, 2314, 3087, 4113, 4627, 5400, 6426, 6940, 7713, 8739, 9253, 24625, 12851, 13365)
	return t
}()

// widePeriods has eight octaves, for files from PC trackers. ProTracker's octaves are the third
// to fifth. An arpeggio past the last note plays the last note.
var widePeriods = func() *periodTable {
	const notes = 8 * 12
	const maxStep = 15
	t := &periodTable{rowLen: notes + maxStep + 1, notes: notes, min: 14, max: 3424}
	for _, row := range ptPeriodTable {
		for octave := range 8 {
			for semitone := range 12 {
				var p int
				switch {
				case octave < 2:
					p = row[semitone] << (2 - octave)
				case octave < 5:
					p = row[(octave-2)*12+semitone]
				default:
					p = row[24+semitone] >> (octave - 4)
				}
				t.periods = append(t.periods, p)
			}
		}
		last := t.periods[len(t.periods)-1]
		for range maxStep + 1 {
			t.periods = append(t.periods, last)
		}
	}
	return t
}()

// periodsForType returns the period table for files with the type tag.
func periodsForType(tag string) *periodTable {
	if layout, ok := layoutForTag(tag); ok && layout.wideRange {
		return widePeriods
	}
	return ptPeriods
}

// row returns the periods for the finetune, starting at the lowest note, and the number of notes.
func (t *periodTable) row(finetune int) ([]int, int) {
	return t.periods[ptFinetuneRowIndex(finetune)*t.rowLen:], t.notes
}

// index returns the first note in periods that isn't lower than period. Past the last note
// it returns the second to last, like ProTracker.
func (t *periodTable) index(periods []int, period int) int {
	for i := range t.notes + 1 {
		if period >= periods[i] {
			return i
		}
	}
	return t.notes - 1
}

// note returns the period for a note at the given finetune. Notes outside the table play their
// period unchanged.
func (t *periodTable) note(period, finetune int) int {
	if period < t.min || period > t.max {
		return period
	}
	untuned, _ := t.row(0)
	periods, _ := t.row(finetune)
	return periods[t.index(untuned, period)]
}

// portaTarget returns the period that a tone portamento to the note slides to.
func (t *periodTable) portaTarget(period, finetune int) int {
	if !t.quirks {
		return t.note(period, finetune)
	}
	periods, _ := t.row(finetune)
	i := t.index(periods, period)
	if finetune < 0 && i > 0 {
		i--
	}
	return periods[i]
}

// glissando rounds period to a note.
func (t *periodTable) glissando(period, finetune int) int {
	periods, _ := t.row(finetune)
	return periods[t.index(periods, period)]
}

// slideUp lowers the period by amount. ProTracker's limit check ignores the sign, so there a period
// that goes below zero isn't clamped.
func (t *periodTable) slideUp(period, amount int) int {
	period -= amount
	if !t.quirks {
		return max(period, t.min)
	}
	if period&0xfff < t.min {
		return period&^0xfff | t.min
	}
	return period
}

// slideDown raises the period by amount.
func (t *periodTable) slideDown(period, amount int) int {
	period += amount
	if !t.quirks {
		return min(period, t.max)
	}
	if period&0xfff > t.max {
		return period&^0xfff | t.max
	}
	return period
}
