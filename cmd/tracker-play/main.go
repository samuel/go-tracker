package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"samuelks.com/dsp"
	"samuelks.com/dsp/pcm"
	"samuelks.com/dsp/sampleio"
	"samuelks.com/tracker"
	"samuelks.com/tracker/mixer"
)

var (
	flagInterpolation = flag.String("inter", "linear", "Interpolation (zerohold, linear, hermite, optimal, sinc)")
	flagLoop          = flag.Bool("loop", false, "Repeat the song until interrupted. Can't be used with -o")
	flagModel         = flag.String("model", "none", "Amiga output filters for MOD: none, a500, or a1200")
	flagNormalize     = flag.Bool("normalize", false, "Scale the output so that its peak is at full scale, without clipping. Needs -o")
	flagOutPath       = flag.String("o", "", "Write to a wav file instead of playing through sound device")
	flagOversample    = flag.Int("oversample", 1, "Oversampling ratio for samples, 1 or 2")
	flagPan           = flag.Int("pan", 128, "Stereo separation from 0 (mono) to 256: hard left and right for MOD, the file's panning for the other formats, which also use it when unset")
	flagRamp          = flag.Duration("ramp", 0, "Volume ramp to prevent clicks, up to 10ms, such as 5ms. It softens sharp attacks. Uses the format's default when unset")
	flagRate          = flag.Int("rate", outputSampleRate, "Sample rate of the wav file, from 8000 to 192000. Needs -o")
	flagStart         = flag.Int("start", 0, "Song position at which to start playback")
	flagTiming        = flag.String("timing", "auto", "MOD timing: auto, cia (ProTracker), or vblank (NoiseTracker: F20 and above set the speed, not the tempo)")
	flagVerbose       = flag.Bool("v", false, "Verbose output")
)

const (
	minRate = 8000
	maxRate = 192000
)

var errInterrupted = errors.New("interrupted")

// renderFrames is the number of frames rendered per chunk when writing a WAV file.
const renderFrames = 4096

func main() {
	log.SetFlags(0)
	flag.Usage = func() {
		//nolint:errcheck // usage text, nothing to do on failure
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s [flags] file.{mod,s3m,xm,it}\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	interp, ok := mixer.InterpolationFromName[*flagInterpolation]
	if !ok {
		return fmt.Errorf("unknown interpolation: %s", *flagInterpolation)
	}
	timing, ok := mixer.TimingFromName[*flagTiming]
	if !ok {
		return fmt.Errorf("unknown timing: %s", *flagTiming)
	}
	model, ok := mixer.AmigaModelFromName[*flagModel]
	if !ok {
		return fmt.Errorf("unknown Amiga model: %s", *flagModel)
	}
	if *flagNormalize && *flagOutPath == "" {
		return errors.New("-normalize needs -o")
	}
	if *flagLoop && *flagOutPath != "" {
		return errors.New("-loop can't be used with -o")
	}
	if *flagRate != outputSampleRate && *flagOutPath == "" {
		return errors.New("-rate needs -o")
	}
	if *flagRate < minRate || *flagRate > maxRate {
		return fmt.Errorf("-rate must be from %d to %d, got %d", minRate, maxRate, *flagRate)
	}
	if *flagRamp < 0 || *flagRamp > mixer.MaxVolumeRamp {
		return fmt.Errorf("-ramp must be from 0 to %v, got %v", mixer.MaxVolumeRamp, *flagRamp)
	}
	if *flagOversample != 1 && *flagOversample != 2 {
		return fmt.Errorf("-oversample must be 1 or 2, got %d", *flagOversample)
	}
	if *flagPan < 0 || *flagPan > 256 {
		return fmt.Errorf("-pan must be from 0 to 256, got %d", *flagPan)
	}
	if *flagStart < 0 {
		return fmt.Errorf("-start must not be negative, got %d", *flagStart)
	}

	file, err := os.Open(flag.Arg(0))
	if err != nil {
		return err
	}
	//nolint:errcheck // reading only, don't care about the error
	defer file.Close()

	song, err := tracker.Load(file, *flagOversample)
	if err != nil {
		return err
	}

	fmt.Printf("%s: %s, %d channels\n", song.Format(), song.Title(), song.Channels())
	for i, name := range song.InstrumentNames() {
		if name == "" {
			continue
		}
		fmt.Printf("%2d %s\n", i+1, name)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second signal ends the process.
	context.AfterFunc(ctx, stop)

	opts := &mixer.PlayerOptions{
		Interpolation: interp,
		Timing:        timing,
		AmigaModel:    model,
		NoGainLimit:   *flagNormalize,
		Loop:          *flagLoop,
	}
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "pan":
			opts.DefaultPan = flagPan
		case "ramp":
			opts.VolumeRamp = flagRamp
		}
	})
	gain := float32(1)
	if *flagNormalize {
		player, err := newPlayer(song, opts)
		if err != nil {
			return err
		}
		if gain, err = normalizeGain(ctx, player); err != nil {
			return err
		}
	}
	player, err := newPlayer(song, opts)
	if err != nil {
		return err
	}
	if *flagVerbose {
		player.SetLogger(func(m string, a ...any) {
			fmt.Printf(m, a...)
		})
	}

	if *flagOutPath != "" {
		return writeWAV(ctx, player, *flagOutPath, *flagRate, gain)
	}
	return play(ctx, player)
}

// newPlayer returns a player at the -start position.
func newPlayer(song tracker.Module, opts *mixer.PlayerOptions) (tracker.Player, error) {
	player, err := song.NewPlayer(*flagRate, opts)
	if err != nil {
		return nil, err
	}
	if *flagStart != 0 {
		if err := player.Seek(*flagStart, 0); err != nil {
			return nil, err
		}
	}
	return player, nil
}

// normalizeGain plays the song to the end and returns the gain that brings its peak to full scale.
func normalizeGain(ctx context.Context, player tracker.Player) (float32, error) {
	var peak float32
	err := render(ctx, player, func(samples [][]float32) error {
		for _, s := range samples {
			for _, v := range s {
				peak = max(peak, v, -v)
			}
		}
		return nil
	})
	if err != nil || peak == 0 {
		return 1, err
	}
	return 1 / peak, nil
}

// writeWAV renders the song to a 16-bit stereo WAV file, with gain applied. If ctx is done before
// the song ends, the file is valid and has the audio up to that point.
func writeWAV(ctx context.Context, player tracker.Player, path string, rate int, gain float32) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create file '%s': %w", path, err)
	}
	err = renderWAV(ctx, player, f, rate, gain)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func renderWAV(ctx context.Context, player tracker.Player, f *os.File, rate int, gain float32) error {
	w, err := sampleio.NewWriter(f, sampleio.Layout{
		Format:   pcm.I16LE,
		Rate:     float64(rate),
		Channels: 2})
	if err != nil {
		return err
	}
	err = render(ctx, player, func(samples [][]float32) error {
		for _, s := range samples {
			dsp.VScale(s, s, gain)
		}
		_, err := w.WritePlanar(samples)
		return err
	})
	// Close writes the header sizes, so the file stays valid when rendering fails.
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return err
}

// render plays the song to the end and calls fn with each block of samples. It returns
// errInterrupted if ctx is done first.
func render(ctx context.Context, player tracker.Player, fn func(samples [][]float32) error) error {
	buf := [][]float32{
		make([]float32, renderFrames),
		make([]float32, renderFrames),
	}
	for {
		if ctx.Err() != nil {
			return errInterrupted
		}
		n, err := player.Process(buf)
		if n != 0 {
			if err := fn([][]float32{buf[0][:n], buf[1][:n]}); err != nil {
				return err
			}
		}
		if errors.Is(err, mixer.ErrEndOfSong) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// play streams the song to the default audio device until it ends or ctx is done.
func play(ctx context.Context, player tracker.Player) error {
	engine := NewEngine(player)
	if err := engine.Start(); err != nil {
		return err
	}
	defer engine.Stop()
	return engine.Wait(ctx)
}
