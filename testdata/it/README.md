# OpenMPT IT test cases

From the OpenMPT test suite: https://wiki.openmpt.org/Development:_Test_Cases/IT

The 10 largest files of the suite (over 165 KB) aren't included, to keep the repository small.

`it/openmpt_test.go` compares every file with it2play, a port of the Impulse Tracker 2 replayer, with its "HQ"
driver at 48 kHz: https://github.com/8bitbubsy/it2play. Each line of `it2play.txt` has a checksum, a number of ticks,
and a file name. The checksum is the CRC-32 of the state during those ticks, without stopping when the song
repeats. A tick is one line of text ending in a newline, with these values separated by spaces:

- the pattern, row, tempo, and global volume
- `number:host,sample,volume,panning,frequency,muted` for each virtual channel that is on and not about to stop. In
  it2play, these are `HostChnNum`, `Smp+1`, `FinalVol32768`, `FinalPan`, `Frequency`, and 1 for `SF_CHN_MUTED`.

The test also renders every file and checks that only the ones marked "silent" are, apart from faint clicks.

| File | Behavior |
|------|----------|
| Autovibrato-Reset.it | A tone portamento doesn't restart the auto-vibrato. |
| Bidi-Loops.it | Ping-pong loops are one point shorter than twice their length. |
| BidiPrecision.it | The length of ping-pong loops is exact. |
| CarryCompatGxxPortaWithIns.it | With compatible Gxx, an instrument number next to a tone portamento carries envelopes from the last note that was allocated. |
| CarryNNA.it | Envelopes carry over whatever the new note action is. |
| cut-carry.it | Envelopes don't carry over from a note that was cut. |
| dct_smp_note_test.it | Duplicate checks need the same instrument, and compare the notes in the pattern. |
| DNA-NoInstr.it | New note actions and duplicate checks for notes without an instrument number. |
| empty_sample_offset.it | A note without a sample is ignored with its offset in instrument mode. |
| emptyslot.it | Empty slots of the note map do nothing. |
| EnvLoopEscape.it | A note off on the tick where the sustain loop ends. |
| EnvLoops.it | All combinations of sustain and normal envelope loops. |
| EnvOffLength.it | A note off on the tick where the sustain loop ends releases the envelope one loop later. Silent. |
| EnvReset.it | When envelopes restart. |
| extreme-filter-test-1.it | Filters with extreme values don't make noise. |
| extreme-filter-test-2.it | More extreme filter values. |
| Fade-Porta.it | A tone portamento after a note that has ended plays the new note without a slide. |
| filter-7F.it | Full cutoff without resonance doesn't filter. |
| filter-nna.it | Filters of notes that play on in the background. |
| filter-reset.it | Z7F next to a note turns the filter off, but not elsewhere. |
| filter-reset-carry.it | The same with carried envelopes. |
| filter-reset-envelope.it | The filter resets for delayed notes. |
| FilterEnvReset.it | A filter envelope doesn't reset a cutoff of 0. |
| FilterPortaSmpChange.it | In sample mode, a tone portamento to another sample resets the filter. |
| FilterPortaSmpChange-InsMode.it | In instrument mode, it doesn't. |
| FilterResetPatDelay.it | The filter resets only on ticks that start the note. |
| FineVolColSlide.it | Fine slides in the volume column run once, even with a row delay. |
| flt-env-carry.it | The filter envelope carries over. |
| fltmacro.it | A macro sets the cutoff from the volume. |
| freqreset-noins.it | A note without an instrument number can change the sample and its C5 speed. |
| globalvol-invalid.it | Vxx above 80 is ignored. Silent. |
| GlobalVolFirstTick.it | Vxx applies on the first tick. |
| GlobalVolume-Macro.it | The macro letters u and v use the volumes of the last tick. |
| gxsmp.it | A tone portamento to an empty slot of the note map is ignored. |
| gxsmp2.it | The same with a change of the sample. |
| gxxtest.it | Another case of it. |
| InitialNoteMemory.it | The first instrument number without a note plays C-0. Silent. |
| InitialNoteMemoryInstrMode.it | The same in instrument mode, where C-0 has no sample. Silent. |
| ins-flt-porta-reset.it | A tone portamento doesn't apply the instrument's filter. |
| InstrAfterMultisamplePorta.it | An instrument number without a note sets the volume and panning of the mapped sample. |
| InstrumentNumberChange.it | An invalid sample number stops the note in sample mode only. |
| JxxTicks.it | The arpeggio restarts on each pass of a row delay. |
| LinearSlides.it | Slides work on frequencies, not periods. |
| LoopBreak.it | Cxx and Bxx on the row where a pattern loop ends. |
| LoopStartAfterPatternEnd.it | A pattern loop can start past the end of the pattern. |
| LxxWith0Portamento-Amiga.it | Lxx without a portamento speed jumps to a higher target. |
| LxxWith0Portamento-Linear.it | The same with linear slides. |
| macro-lastnote.it | The macro letter n is the last note, without note cuts. Silent. |
| MacroExtendedParam.it | The macro letter z in a fixed macro is the whole parameter. Silent. |
| MultisampleVolumeSwitch.it | Each note sets the global volume of its sample. Silent. |
| MultiZxx.it | A macro can have more than one message. Silent. |
| NoMap.it | Empty slots of the note map. |
| NoMapEffects.it | All effects next to an empty slot of the note map are ignored. |
| NoSlide.it | A tone portamento after a stopped note. |
| NoteFade-InsMode.it | A note fade fades the note out in instrument mode. |
| NoteFade-SmpMode.it | It does nothing in sample mode. |
| noteoff2.it | An instrument number next to a note off sets the volume, but not the sample. |
| noteoff3.it | The same with old effects, where the note doesn't fade. |
| NoteOffInstr.it | A note cut stops the sample. Silent. |
| Off-Porta.it | A tone portamento doesn't undo a note off. |
| Off-Porta-CompatGxx.it | With compatible Gxx, it does. |
| OffsetWithInstr.it | An offset works next to an instrument number without a note. Silent. |
| PanbrelloHold.it | The panning of a panbrello stays until the next panning command or note. Silent. |
| PanReset.it | An instrument number without a note doesn't reset the panning. Silent. |
| PanResetInstr.it | The panning of an instrument doesn't change the channel's. Silent. |
| PatternDelay-NoteDelay.it | A note delay plays again each time that SEx repeats the row. |
| PatternDelays.it | S6x add up, and of several SEx the first counts. |
| PatternDelaysRetrig.it | Each pass of a repeated row has a first tick. |
| PitchPanReset.it | A note off doesn't apply the pitch-pan separation. Silent. |
| porta-offset.it | An offset works next to a tone portamento. |
| PortaCutCompat.it | Compatible Gxx when no note is playing. |
| PortaInsNum.it | A tone portamento to another sample plays the new sample. |
| PortaInsNumCompat.it | With compatible Gxx, the old sample plays on. |
| PortaJustStoppedNote.it | A tone portamento on the tick after the note ended is ignored. |
| PortaReset.it | A new note resets the portamento target. |
| PortaResetAfterRetrigger.it | So does an instrument number that restarts a note. Silent. |
| PortaSample.it | A tone portamento with a change of the instrument. |
| PortaSampleCompat.it | The same with compatible Gxx. |
| RandomPan.it | Random panning applies together with a panning envelope. |
| RandomWaveform.it | The speed of a random panbrello is the number of ticks that a value lasts. |
| ResetEnvNoteOffOldFx.it | With old effects, an instrument number next to a note off restarts the envelopes. |
| ResetEnvNoteOffOldFx2.it | The sustain loop is released, but the note doesn't fade. |
| retrig.it | Qxy and envelopes. |
| retrig-short.it | Qxy doesn't restart a sample that has ended. |
| s77.it | S77 to S7C pause and resume the envelopes. |
| S7B_StillAppliesFilter.it | A filter envelope that is turned off still filters. Silent. |
| s7xinsnum.it | S7x changes the new note action of the current note only. |
| SampleNumberChange.it | A sample number without a note changes the sample. |
| SampleSustainAfterPorta.it | A released sustain loop stays released after a tone portamento to another sample. |
| SampleSustainAfterPortaCompatGxx.it | The same with compatible Gxx. |
| SampleSustainAfterPortaInstrMode.it | In instrument mode, the second change uses the sustain loop again. |
| sbx-priority.it | A pattern loop on the right of a Bxx plays first. |
| scx.it | An instrument number after SCx or a note cut. |
| SCx-Reset.it | An instrument number after SCx restarts the note at its original pitch. |
| SlideDelay.it | Commands in the volume column wait for a note delay. Silent. |
| SmpInsPanSurround.it | The panning of a sample or instrument turns surround off. |
| StoppedInstrSwap.it | An instrument number is remembered while nothing plays. Silent. |
| surround-pan.it | Envelopes, random panning, and panbrello don't change surround. |
| SwapNNA.it | A tone portamento to another instrument resets the new note action. Silent. |
| swing1.it | Random volume with a volume of 0. |
| swing2.it | The same, without any sound. Silent. |
| swing3.it | How random volume applies. |
| swing4.it | More random volume. |
| swing5.it | More random volume. |
| tickdelay.it | A note delay longer than the row never plays. |
| tremolo.it | Tremolo waveforms. |
| vibrato.it | Vibrato waveforms. |
| vibrato-oldfx.it | With old effects, the vibrato is inverted. |
| VibratoDouble.it | Vibrato in the volume column and as a command add up. |
| VibratoSweep0.it | Auto-vibrato with a speed of 0 does nothing. Silent. |
| vol-env-carry.it | The volume envelope carries over. |
| VolColMemory.it | Volume slides in the volume column share a memory of their own. Silent. |
| VolColNoSlideMemoryPropagation.it | They don't set the memory of Dxy. Silent. |
| Volume-Macro-Letters.it | The macro letters u and v are at least 1. Silent. |
| weirdloop.it | Pattern loops and jumps. The voice says "1 4 2 1 4 2", then repeats "3 4 2". |
