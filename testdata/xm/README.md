# OpenMPT XM test cases

From the OpenMPT test suite: https://wiki.openmpt.org/Development:_Test_Cases/XM

The 24 largest files of the suite (over 170 KB) aren't included, to keep the repository small.

`xm/openmpt_test.go` compares every file with ft2play, a port of the FastTracker 2.09 replayer:
https://github.com/8bitbubsy/ft2play. Each line of `ft2.txt` has a checksum, a number of ticks, and a
file name. The checksum is the CRC-32 of the state during those ticks, without stopping when the song
repeats. A tick is one line of text ending in a newline: the position and row before the tick, and
`volume,panning,period` for each channel after it (`finalVol`, `finalPan`, and `finalPeriod` in ft2play),
separated by spaces.

The test also renders every file and checks that only the ones marked "silent" are.

| File | Behavior |
|------|----------|
| 3xx-no-old-samp.xm | An offset past the end stops the note, and a tone portamento doesn't restart it. |
| ArpeggioClamp.xm | Arpeggio notes are limited to B-7, unlike the base note. |
| AutoVibratoSweepKeyOff.xm | A key off during the auto-vibrato sweep reduces the depth to one sweep step. |
| BidiPrecision.xm | The length of ping-pong loops is exact. Silent. |
| DelayCombination.xm | A note delay longer than the speed never plays, even with a pattern delay. Silent. |
| DelayVolume.xm | A delayed note without an instrument keeps the volume and panning. Silent. |
| E90.xm | E90 starts the note on tick 0 and has no memory. Silent. |
| EnvOff.xm | Envelopes after a key off end at the right tick. |
| FT2PanLaw.xm | The square-root pan law. |
| FadeoutPickup.xm | A tone portamento picks up a note that has faded out. |
| FineVol-LinkMem.xm | EAx and EBx have separate memory. Silent. |
| Finetune-Precision.xm | The low 3 bits of the finetune are ignored. |
| GlobalVolume.xm | Gxx doesn't apply to channels on its left on the same tick. |
| NoteLimit.xm | A note that is out of range with the relative note is ignored, but its instrument number isn't. |
| NoteLimit2.xm | The range check uses the relative note of the new instrument. |
| NoteOff.xm | A key off mutes the sample but doesn't stop it. |
| NoteOffInstrChange.xm | An instrument number after a key off resets it. |
| NoteOffVolume.xm | A volume next to a key off without an envelope is audible. |
| Off-Porta.xm | A tone portamento without an instrument doesn't reset the key off and fadeout. |
| OffsetRange.xm | Offsets past the end of a sample stop it. |
| OffsetWithoutNote.xm | 9xx sets its memory only next to a note. |
| PanMemory.xm | Panning and instrument numbers. |
| PanMemory2.xm | More panning and instrument numbers. |
| PanOff.xm | Key off, note delay, and panning in the volume column. |
| PanSlideMem.xm | Panning slides in the volume column don't set the memory of Pxy. Silent. |
| PanSlideZero.xm | A slide left by 0 in the volume column sets the panning to the left. |
| PanSustainRelease.xm | A panning envelope at its sustain point isn't released. Silent. |
| PatLoop-Break.xm | E6x with Dxx. |
| PatLoop-Infinite.xm | E6x that is reached again. |
| PatLoop-Jumps.xm | E6x with jumps. |
| PatLoop-Overflow.xm | A pattern can start at a row past its end, which goes on to the next pattern. |
| PatLoop-Various.xm | E6x and Dxx. A voice says "Success". |
| PatLoop-Weird.xm | E6x and jumps. The voice says "1 4 2", then "3 4 2". |
| PatternDelay-NoteDelay.xm | A note delay plays again each time that EEx repeats the row. |
| PatternDelays.xm | Of several EEx on a row, the rightmost counts. |
| PatternDelaysRetrig.xm | Repeated rows don't run the effects of tick 0. |
| Pickup.xm | The sound never goes silent between the notes. |
| Porta-LinkMem.xm | 1xx, 2xx, E1x, E2x, X1x, and X2x have separate memory. |
| Porta-Pickup.xm | An instrument number doesn't reset the portamento target. |
| PortaDelay.xm | A tone portamento next to a note delay uses the old speed and target. |
| PortaJustStoppedNote.xm | A tone portamento just after the sample ended doesn't restart it. |
| PortaResetDirection.xm | The portamento direction turns around at the target. Silent. |
| RetrigFade.xm | A key off with an instrument number and a retrigger keeps fading out. |
| SampleChange.xm | A new sample with the settings of the last instrument. |
| SamplePortaInInstrument.xm | An instrument number with a tone portamento restores the settings of the playing sample. Silent. |
| SetEnvPos.xm | Lxx sets the panning envelope only if the volume envelope has a sustain point. Silent. |
| TremorInstr.xm | Instrument numbers reset the tremor. |
| TremorRecover.xm | Volume commands end the silence after a tremor. |
| VibratoCombinations.xm | A vibrato in the volume column doesn't reset the pitch. |
| VibratoDouble.xm | A vibrato in both columns advances twice. |
| VolColDelay.xm | Volume column slides next to a note delay skip tick 0. |
| delay2.xm | A note delay without a note repeats the last note. Both channels play the same. |
| delaycut.xm | Note delays with key offs. |
| envretrig.xm | A note delay restarts the envelopes. |
| lowest.xm | Notes below the lowest one. |
| pathead.xm | Pattern headers with another size. |
| porta-delay.xm | A tone portamento next to a note delay. |
