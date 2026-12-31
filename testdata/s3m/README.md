# OpenMPT S3M test cases

From the OpenMPT test suite: https://wiki.openmpt.org/Development:_Test_Cases/S3M

In most cases the player's output is on the left channel and a Scream Tracker 3 render is on
the right, or two channels play a sample against its negation so correct playback is silent.

`s3m/openmpt_test.go` renders every file to the end and checks the cases marked "automated"
below. go-tracker follows ST3.21 with a Sound Blaster, so cases that test the Gravis Ultrasound
driver behave differently, and AdLib instruments are silent.

| File | Behavior | Test |
|------|----------|------|
| AdlibZeroVolumeNote.s3m | An AdLib note at volume 0 doesn't stop the next note from sounding. | AdLib, silent |
| FreqLimits.s3m | Sliding the period up to 0 stops the note; sliding down stops at the maximum period. | automated |
| LoopReset.s3m | Each new pattern resets the pattern loop start: seven notes each time pattern 1 plays. | automated |
| NOP.s3m | An empty command with a nonzero parameter sets the parameter memory: the J00 that follows plays J37. | automated (state; AdLib) |
| NoCombinedSlidesOnFirstTick-Fast.s3m | Kxy and Lxy don't run on tick 0, with ST3.00 slides. Silent. | automated |
| NoCombinedSlidesOnFirstTick-Normal.s3m | Kxy and Lxy don't run on tick 0. Silent. | automated |
| OffsetLoopWraparound.s3m | On a GUS an offset past a looped sample's end wraps to the loop start; on a Sound Blaster, as in go-tracker, the note stops. | GUS only |
| OffsetPastSampleEnd.s3m | An offset past the end of a sample stops it. | listen |
| OxxMemory.s3m | A note without an instrument reuses the last offset, but offsets don't add up. Silent. | automated |
| OxxMemoryWithRetrig.s3m | Oxx and Qxy with and without instrument numbers. Left and right match. | automated |
| ParamMemory.s3m | D, E, F, I, J, K, L, Q, R, and S share the last nonzero parameter; H and U keep their own, and H also sets R's. Channel 0 uses the memory and channel 1 spells it out. | automated (state) |
| PatternDelays.s3m | Only the first SEx on a row counts. Rows 6 on test S6x against Impulse Tracker; ST3 has no S6x. | automated (rows 0–5) |
| PatternDelaysRetrig.s3m | Each repetition of an SEx row runs tick 0 again, so fine slides repeat. | listen |
| PeriodLimit.s3m | The output period is at least 64, and period 0 stops the channel. Left and right match. | automated |
| PeriodLimitUpper.s3m | The period is at most 32767. Compared with the ST3 render using zero-hold interpolation. | automated |
| PortaAfterArp.s3m | E and F after an arpeggio slide from the last arpeggio note; G doesn't. | automated |
| PortaSmpChange.s3m | OpenMPT keeps the old sample when an instrument number comes with G. A Sound Blaster switches the sample data at once, as go-tracker does, keeping the position. | differs (GUS behavior) |
| RetrigAfterNoteCut.s3m | Qxy doesn't retrigger a note cut with ^^^ or SCx. Left and right match. | automated |
| RetrigSlide.s3m | Qxy doesn't reset the pitch after a slide. Channel 1 plus the AdLib channel matches channel 3. | AdLib |
| TonePortamentoWithAdlibNote.s3m | Tone portamento next to an AdLib note. | AdLib, silent |
| VibratoTypeChange.s3m | H and U share vibrato memory, so K plays a normal vibrato after U. Silent. | automated |
| weirdloop.s3m | A broken pattern loop: "1", then "4 2 1 2" forever. The order list ends the song after the first pass unless the Loop option is set. | listen |
