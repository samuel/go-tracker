# go-tracker

A player for module music (tracker) files, written in Go. It plays MOD files (ProTracker and
compatible variants), Scream Tracker 3 (S3M), FastTracker 2 (XM), and Impulse Tracker 2 (IT) files
through the default audio device or renders them to WAV. S3M playback follows Scream Tracker 3.21, XM
playback FastTracker 2.09, and IT playback Impulse Tracker 2.14, including their quirks. AdLib
instruments are silent, and MIDI instruments in IT files play their samples.

## Building

Requires Go 1.27.

```bash
go build ./...
go test ./...
```

## Commands

`tracker-play` plays a song, or renders it to a 16-bit stereo WAV file with `-o`:

```bash
go run ./cmd/tracker-play file.mod
go run ./cmd/tracker-play file.s3m
go run ./cmd/tracker-play file.xm
go run ./cmd/tracker-play file.it
go run ./cmd/tracker-play -inter sinc -oversample 2 -o out.wav file.mod
```

| Flag | Default | Meaning |
|---|---|---|
| `-inter` | `linear` | Interpolation: `zerohold`, `linear`, `hermite`, `optimal`, or `sinc` |
| `-oversample` | 1 | Oversample sample data 1× or 2× before playback |
| `-pan` | 128 | Stereo separation, from 0 (mono) to 256: hard left and right for MOD, the file's panning for the other formats, which also use it when the flag is unset |
| `-start` | 0 | Song position to start at, with the tempo and volumes that the song has there |
| `-timing` | `auto` | How MOD files use Fxx: `cia` (ProTracker: F20 and above set the tempo, F00 ends the song), `vblank` (NoiseTracker: F20 and above set the speed, F00 is ignored), or `auto` to detect it |
| `-model` | `none` | Amiga output filters for MOD files: `none`, `a500` (4.4 kHz low-pass), or `a1200`. E00 in a song turns on the Amiga's "LED" low-pass filter with any of them |
| `-loop` | | Repeat the song until interrupted. Can't be used with `-o` |
| `-o` | | Write a WAV file instead of playing. If interrupted, the file keeps the audio up to that point |
| `-ramp` | | Volume ramp that prevents clicks, up to `10ms`, such as `5ms`. It softens sharp attacks, so it is off by default for MOD and S3M. The default for XM and IT is `5ms` |
| `-rate` | 44100 | With `-o`, the sample rate of the WAV file, from 8000 to 192000 |
| `-normalize` | | With `-o`, scale the output so that its peak is at full scale, instead of clipping loud parts |
| `-v` | | Log rows as they play |

`tracker-info` prints the format, title, channel, instrument, pattern, and position counts, and the
effects used, for every MOD, S3M, XM, and IT file under a path, including inside ZIP files. It continues after
files that it can't read, and then exits with status 1:

```bash
go run ./cmd/tracker-info ~/music
```

## Packages

- `tracker` (root) — `Load` detects the format and returns a `Module`, whose `NewPlayer` returns
  a `Player`.
- `mixer` — Format-independent playback: voices, interpolation, oversampling, the tick clock,
  panning, and soft clipping.
- `mod` — The MOD decoder and encoder, and a port of the ProTracker 2 replay routine (from
  pt2-clone).
- `s3m` — The Scream Tracker 3 (S3M) decoder and a port of the ST3.21 replay routine (from
  st3play).
- `xm` — The FastTracker 2 (XM) decoder, for files of version 1.04, and a port of the FT2.09
  replay routine (from ft2play).
- `it` — The Impulse Tracker (IT) decoder, and a port of the IT 2 replay routine with resonant filters
  (from it2play). `MessageLines` returns the message that the author attached to a song.

## Library use

```go
f, err := os.Open("song.mod")
// ...
m, err := tracker.Load(f, 1)
// ...
p, err := m.NewPlayer(48000, &mixer.PlayerOptions{Interpolation: mixer.Sinc})
// ...
buf := [][]float32{make([]float32, 1024), make([]float32, 1024)}
for {
	n, err := p.Process(buf)
	// use buf[0][:n] and buf[1][:n]
	if errors.Is(err, mixer.ErrEndOfSong) {
		break
	} else if err != nil {
		return err
	}
}
```

## License

MIT; see [LICENSE](LICENSE). The replayers are ports of pt2-clone, st3play, ft2play, and it2play by Olav Sørensen,
under the BSD 3-Clause License; see [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md). The songs in `testdata` are
from the [OpenMPT wiki](https://wiki.openmpt.org/Development:_Test_Cases/IT), whose content is available under
Creative Commons Attribution-ShareAlike unless otherwise noted.
