package it

// startNote maps the note of the row to a sample, and runs the row's command, which plays the note. An
// instrument without a sample for the note makes the channel ignore the row.
func (p *Player) startNote(ch *channel) {
	if ch.mask&(maskNote|maskInstrument) != 0 {
		if !p.hasFlag(FlagInstruments) || ch.note >= numNotes || ch.instrument == 0 {
			ch.mappedNote = ch.note
			ch.sample = ch.instrument
		} else {
			mapped := p.instrumentAt(ch.instrument).NoteMap[ch.note]
			ch.mappedNote, ch.sample = mapped.Note, mapped.Sample
			if ch.sample == 0 {
				return
			}
		}
	}
	p.startCommand(ch)
	ch.flags |= channelRowRead
	p.applyMute(ch)
}

func (p *Player) applyMute(ch *channel) {
	if p.module.ChannelSettings[ch.index].Muted && ch.flags&channelOn != 0 {
		ch.slot.flags |= slotMuted
	}
}

// playNote plays the note of the row, and then its instrument number and volume column. This is what Impulse
// Tracker does for a row without a command.
func (p *Player) playNote(ch *channel) {
	// Flags that change until finishRow don't count, apart from these and the one of the volume column.
	flags := ch.flags &^ channelUpdateVolume
	if ch.mask&(maskNote|maskInstrument) == 0 {
		p.setRowVolume(ch, flags)
		return
	}
	on := flags&channelOn != 0
	if ch.mappedNote >= numNotes {
		if on {
			s := ch.slot
			switch ch.mappedNote {
			case NoteOff:
				s.flags |= slotNoteOff
				p.continueNote(ch, s, flags)
				return
			case NoteCut:
				flags &^= channelOn
				s.flags |= slotStop
			default:
				s.flags |= slotFadeout
			}
		}
		p.setRowVolume(ch, flags)
		return
	}
	if on && ch.mask&maskNote == 0 && ch.slot.note == ch.note && ch.slot.instrument == ch.instrument {
		p.setRowVolume(ch, flags)
		return
	}
	if on && ch.mask&maskVolume != 0 && ch.volumeColumn >= volPorta && ch.volumeColumn < volVibrato {
		p.startVolumeCommand(ch)
		return
	}
	s := p.allocate(ch, &flags)
	if s == nil {
		p.setRowVolume(ch, flags)
		return
	}
	s.volume, s.volumeSet = ch.volumeSet, ch.volumeSet
	if !p.hasFlag(FlagInstruments) && s.sample.HasPan {
		ch.pan, s.pan = s.sample.Pan, s.sample.Pan
	}
	s.moveTo(0)
	s.frequencySet = noteFrequency(s.sample, ch.mappedNote)
	s.frequency = s.frequencySet
	flags |= channelOn
	flags &^= channelPorta
	p.continueNote(ch, s, flags)
}

func noteFrequency(s *Sample, note uint8) int32 {
	return int32(uint32(uint64(s.C5Speed) * uint64(pitchTable[note]) >> 16))
}

// moveTo sets the position to a frame of the file.
func (s *slot) moveTo(frame int) {
	s.start, s.startBackward = frame, false
	s.flags |= slotMoved
}

// continueNote handles the instrument number and volume column next to a note or note off.
func (p *Player) continueNote(ch *channel, s *slot, flags channelFlags) {
	s.updateLoop()
	if ch.mask&(maskInstrument|maskVolume) == 0 {
		p.finishRow(ch, flags)
		return
	}
	if p.hasFlag(FlagInstruments) && p.hasFlag(FlagOldEffects) && ch.mask&maskInstrument != 0 {
		s.fadeout = maxFadeout
		p.initInstrument(ch, s, p.instrumentAt(ch.instrument))
	}
	p.setRowVolume(ch, flags)
}

// setRowVolume sets the volume from the volume column, or the sample's default volume next to an instrument
// number.
func (p *Player) setRowVolume(ch *channel, flags channelFlags) {
	hasVolume := ch.mask&maskVolume != 0
	volume := ch.volumeColumn
	if !hasVolume || volume > maxVolume {
		if hasVolume && isPan(volume) {
			ch.flags = ch.flags&channelUpdateVolume | flags
			p.setPan(ch, volume-volPan)
		}
		if ch.mask&maskInstrument == 0 || ch.sample == 0 {
			p.finishRow(ch, flags)
			return
		}
		volume = p.sampleAt(ch.sample).Volume
	}
	ch.volumeSet = volume
	if flags&channelOn != 0 {
		ch.slot.setVolume(volume)
	}
	p.finishRow(ch, flags)
}

func isPan(volume uint8) bool {
	return volume >= volPan && volume <= volPan+maxVolume
}

func (s *slot) setVolume(volume uint8) {
	s.volume, s.volumeSet = volume, volume
	s.flags |= slotRecalcVolume
}

// setVolume sets the volume of the channel and its note.
func (ch *channel) setVolume(volume uint8) {
	ch.volumeSet = volume
	ch.slot.setVolume(volume)
}

func (p *Player) finishRow(ch *channel, flags channelFlags) {
	random := ch.flags&channelRandom != 0
	ch.flags = ch.flags&channelUpdateVolume | flags
	if random {
		p.randomize(ch)
	}
	p.startVolumeCommand(ch)
}

// randomize applies the instrument's random volume and panning to a new note.
func (p *Player) randomize(ch *channel) {
	s := ch.slot
	ch.flags &^= channelRandom
	value := int(int8(p.random()))
	if s.inst.RandomVolume != 0 {
		change := int(s.inst.RandomVolume)*value>>6 + 1
		volume := int(s.sampleVolume)
		s.sampleVolume = uint8(max(0, min(128, volume+change*volume/199)))
	}
	value = int(int8(p.random()))
	if s.inst.RandomPan != 0 && s.pan != PanSurround {
		pan := int(s.pan) + int(s.inst.RandomPan)*value>>7
		s.pan = uint8(max(0, min(64, pan)))
		s.panSet = s.pan
	}
}

// initInstrument sets the values of a note that come from the instrument, and restarts the envelopes.
func (p *Player) initInstrument(ch *channel, s *slot, inst *Instrument) {
	s.inst = inst
	s.newNote, s.action = inst.NewNote, inst.Action
	s.channelVolume = ch.volume

	pan := ch.pan
	if inst.HasPan {
		pan = inst.Pan
	}
	if sample := p.sampleAt(ch.sample); sample.HasPan {
		pan = sample.Pan
	}
	if pan != PanSurround {
		change := int(int8(ch.note-inst.PitchPanCenter)) * int(inst.PitchPan) >> 3
		pan = uint8(max(0, min(64, int(pan)+change)))
	}
	s.pan, s.panSet = pan, pan

	s.volumeEnvelope = envelopeState{value: 64 << 16, delta: s.volumeEnvelope.delta}
	s.panEnvelope = envelopeState{delta: s.panEnvelope.delta}
	s.pitchEnvelope = envelopeState{delta: s.pitchEnvelope.delta}
	s.cutoff = 0
	s.flags = slotOn | slotRecalcPan | slotRecalcVolume | slotFrequency | slotNew | s.flags&slotMoved
	for _, e := range []struct {
		envelope *Envelope
		flag     slotFlags
		state    func(*slot) *envelopeState
	}{
		{&inst.VolumeEnvelope, slotVolumeEnvelope, func(s *slot) *envelopeState { return &s.volumeEnvelope }},
		{&inst.PanEnvelope, slotPanEnvelope, func(s *slot) *envelopeState { return &s.panEnvelope }},
		{&inst.PitchEnvelope, slotPitchEnvelope, func(s *slot) *envelopeState { return &s.pitchEnvelope }},
	} {
		if e.envelope.Flags&EnvelopeEnabled == 0 {
			continue
		}
		s.flags |= e.flag
		if p.lastSlot != nil && e.envelope.Flags&EnvelopeCarry != 0 {
			*e.state(s) = *e.state(p.lastSlot)
			if e.flag == slotVolumeEnvelope {
				s.cutoff = p.lastSlot.cutoff
			}
		}
	}

	ch.flags |= channelRandom
	s.filterEnvelope, s.resonance = maxFilterEnvelope, 0
	if inst.HasCutoff {
		p.setCutoff(ch, s, inst.Cutoff)
	}
	if inst.HasResonance {
		s.resonance = inst.Resonance
		p.setResonance(ch, s, inst.Resonance)
	}
}

// allocate finds a slot for the channel's new note. It returns nil if there is nothing to play, and clears
// channelOn in flags if the channel's note ends.
func (p *Player) allocate(ch *channel, flags *channelFlags) *slot {
	p.lastSlot = nil
	if !p.hasFlag(FlagInstruments) {
		return p.initSampleSlot(ch, flags)
	}
	if ch.instrument == 0 {
		return nil
	}
	inst := p.instrumentAt(ch.instrument)
	check := inst.Check != DuplicateNone && (inst.Check != DuplicateSample || ch.sample <= 128)
	if *flags&channelOn != 0 {
		s := ch.slot
		if s.inst == inst {
			p.lastSlot = s
		}
		if s.newNote != NewNoteCut {
			s.host |= disowned
		}
		// The duplicate check is only for channels whose note plays on.
		check = s.leave(s.newNote) && check
	}
	for check {
		s := p.findDuplicate(ch, inst)
		if s == nil {
			break
		}
		action := NewNoteCut
		if inst.Action != DuplicateCut {
			action = NewNoteAction(inst.Action) + 1
			// The search doesn't find the note again.
			s.action = DuplicateCut
		}
		check = s.leave(action)
	}
	return p.initInstrumentSlot(ch, p.findSlot(ch), inst, flags)
}

// leave applies a new note action. It reports false if the note stops, which silent notes always do.
func (s *slot) leave(action NewNoteAction) bool {
	if action == NewNoteCut || s.volumeSet == 0 || s.channelVolume == 0 || s.sampleVolume == 0 {
		s.flags |= slotStop
		s.host |= disowned
		return false
	}
	switch {
	case action == NewNoteOff:
		s.flags |= slotNoteOff
		s.updateLoop()
	case action >= NewNoteFade:
		s.flags |= slotFadeout
	}
	return true
}

// findDuplicate returns an earlier note of the channel that the new one duplicates, or nil.
func (p *Player) findDuplicate(ch *channel, inst *Instrument) *slot {
	for i := range p.slots {
		s := &p.slots[i]
		if s.flags&slotOn == 0 || s.host != ch.index|disowned || s.instrument != ch.instrument || s.action != inst.Action {
			continue
		}
		switch inst.Check {
		case DuplicateNote:
			if s.note != ch.note {
				continue
			}
		case DuplicateSample:
			if s.sampleNumber != ch.sample-1 {
				continue
			}
		case DuplicateNone, DuplicateInstrument:
		}
		return s
	}
	return nil
}

// findSlot returns a free slot, or else the one with the least important note. It returns nil if channels
// control all notes.
func (p *Player) findSlot(ch *channel) *slot {
	for i := range p.slots {
		if p.slots[i].flags&slotOn == 0 {
			return &p.slots[i]
		}
	}

	// The softest note of the sample that plays most often, if it plays more than twice.
	var counts [256]int
	var softest [256]*slot
	for i := range p.slots {
		s := &p.slots[i]
		n := s.sampleNumber
		counts[n]++
		if s.host&disowned != 0 && (softest[n] == nil || s.finalVolume128() < softest[n].finalVolume128()) {
			softest[n] = s
		}
	}
	var found *slot
	most := 2
	for n, count := range counts {
		if count > most {
			most, found = count, softest[n]
		}
	}
	if found != nil {
		return found
	}

	// The softest note of the channel with the most notes, if its sample plays more than once.
	var hosts [maxChannels]int
	for i := range p.slots {
		hosts[p.slots[i].host&(maxChannels-1)]++
	}
	for found == nil {
		host, most := 0, 1
		for i, count := range hosts {
			if count > most {
				most, host = count, i
			}
		}
		if most <= 1 {
			return p.softestSlot()
		}
		found = p.softestRepeated(uint8(host)|disowned, ch.sample-1)
		hosts[host] = 0
	}
	// The softest note of that sample.
	lowest := 255
	sample := found.sampleNumber
	for i := range p.slots {
		s := &p.slots[i]
		if s.sampleNumber == sample && s.host&disowned != 0 && int(s.finalVolume128()) < lowest {
			found, lowest = s, int(s.finalVolume128())
		}
	}
	return found
}

// softestSlot returns the softest note without a channel.
func (p *Player) softestSlot() *slot {
	var found *slot
	for i := range p.slots {
		s := &p.slots[i]
		if s.host&disowned != 0 && (found == nil || s.finalVolume128() <= found.finalVolume128()) {
			found = s
		}
	}
	return found
}

// softestRepeated returns the softest note of a host whose sample also plays in another slot or is the new one.
func (p *Player) softestRepeated(host, newSample uint8) *slot {
	var found *slot
	for i := range p.slots {
		s := &p.slots[i]
		if s.host != host || found != nil && s.finalVolume128() >= found.finalVolume128() {
			continue
		}
		repeated := s.sampleNumber == newSample
		for j := range p.slots {
			n := p.slots[j].sampleNumber
			repeated = repeated || j != i && (n == newSample || n == s.sampleNumber)
		}
		if repeated {
			found = s
		}
	}
	return found
}

// initInstrumentSlot sets up a slot for a note of an instrument. It returns nil if there is no sample.
func (p *Player) initInstrumentSlot(ch *channel, s *slot, inst *Instrument, flags *channelFlags) *slot {
	if s == nil {
		*flags &^= channelOn
		return nil
	}
	ch.slot = s
	s.host, s.owner = ch.index, ch
	s.vibratoDepth, s.vibratoPos = 0, 0
	p.initInstrument(ch, s, inst)
	s.sampleVolume = inst.GlobalVolume
	return p.initSlotSample(ch, s, flags, func(sample *Sample) uint8 {
		return uint8(int(sample.GlobalVolume) * int(inst.GlobalVolume) >> 6)
	})
}

// initSampleSlot sets up the channel's slot for a note of a module without instruments. The slot maxChannels
// after it has the note that was cut off until the end of the tick, as in Impulse Tracker.
func (p *Player) initSampleSlot(ch *channel, flags *channelFlags) *slot {
	s := &p.slots[ch.index]
	if s.flags&slotOn != 0 {
		s.flags |= slotStop
		s.host |= disowned
		p.copySlot(&p.slots[int(ch.index)+maxChannels], s)
	}
	ch.slot = s
	s.host, s.owner = ch.index, ch
	s.channelVolume = ch.volume
	s.pan, s.panSet = ch.pan, ch.pan
	s.vibratoDepth, s.vibratoPos = 0, 0
	s.filterEnvelope, s.resonance = maxFilterEnvelope, 0
	s.flags = slotOn | slotRecalcPan | slotRecalcVolume | slotFrequency | slotNew
	return p.initSlotSample(ch, s, flags, func(sample *Sample) uint8 { return sample.GlobalVolume * 2 })
}

// initSlotSample sets the sample of a new note. It returns nil if there is no sample to play.
func (p *Player) initSlotSample(ch *channel, s *slot, flags *channelFlags, volume func(*Sample) uint8) *slot {
	s.fadeout = maxFadeout
	s.note, s.instrument = ch.note, ch.instrument
	sample := p.sampleAt(ch.sample)
	if ch.sample > 0 {
		s.sampleNumber = ch.sample - 1
		s.sample = sample
	}
	if sample.Length == 0 {
		s.flags = 0
		*flags &^= channelOn
		return nil
	}
	s.sampleVolume = volume(sample)
	return s
}

// copySlot copies a note to another slot. The voice of that slot doesn't play it.
func (p *Player) copySlot(to, from *slot) {
	index := to.index
	*to = *from
	to.index = index
	to.playing = false
}
