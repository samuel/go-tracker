# OpenMPT MOD test cases

From the OpenMPT test suite: https://wiki.openmpt.org/Development:_Test_Cases/MOD

In most cases the player's output is on the left channel and a ProTracker reference is on
the right, or the left channel mixes a sample with its negation so correct playback is
silent. Files with a sample named `PT2.3d`, `pt2-win32 render`, `PT 3.10 Output`, or
`XMPlay` include a reference render as a sample.

`mod/openmpt_test.go` renders every file to the end and checks the cases marked
"automated" below.

| File | Behavior | Test |
|------|----------|------|
| AmigaLimitsFinetune.mod | Period clamping depends on the sample's finetune. Both notes stay in tune. | |
| ArpWraparound.mod | Arpeggio past the Amiga range wraps around: the first note too high plays period 0 (DC), the next wraps to C-1. | |
| DelayBreak.mod | With EEx and Dxx on the same row, the break's target row is skipped and the row after it plays. | automated |
| finetune.mod | E5x applies without a note and is affected by 3xx. | |
| InstrDelay.mod | With a note delay, the new instrument's volume, finetune, and sample pointer load on tick 0. The new sample starts when the current looped sample reaches its loop end. | |
| NoteDelay-NextRow.mod | A note delay longer than the speed plays the note on tick 0 of the next row, if that row has no note, continuing where the previous note left off. | |
| PatLoop-Break.mod | A pattern break doesn't reset the pattern loop counter: two noise bursts, then "success". | automated |
| PatternDelaysRetrig.mod | Fine slides and note delays repeat on each EEx row repetition. | |
| PatternJump.mod | Bxx resets a Dxx to its left. The "success" sample plays, "fail" doesn't. | automated |
| PortaSmpChange.mod | A different sample with portamento applies the new default volume; the old sample plays until its end or loop end. | |
| PortaSwapPT.mod | A sample swap without portamento keeps the old finetune; with portamento the new finetune applies at once and the new sample starts after the old loop ends. | |
| PortaTarget.mod | A new note doesn't reset the portamento target; reaching the target resets it. | |
| PTInstrSwap.mod | An instrument number without a note applies the instrument settings at once but switches samples at the end of the current sample or loop. | |
| PTInstrVolume.mod | An instrument number without a note applies the instrument, and the next note plays it. The left channel cancels to silence. | automated |
| PTRetrigger.mod | E9x retrigger compared against a ProTracker render. | |
| ptoffset.mod | ProTracker adds the 9xx offset twice. Left and right sound identical. | automated |
| PTSwapEmpty.mod | Swapping from an empty sample slot back to a sample restarts it immediately. | |
| TempoChange.mod | Tempo changes apply after the first tick. | |
| VibratoReset.mod | Vibrato and tremolo don't advance or apply on tick 0. | |
