package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/samuel/go-wave/wave"
	"github.com/samuel/gomod/mod"
)

var (
	flagInterpolation = flag.String("inter", "linear", "Interpolation (zerohold, linear, hermite, optimal, sinc)")
	flagOutPath       = flag.String("o", "", "Write to a wav file instead of playing through sound device")
	flagOversample    = flag.Int("oversample", 1, "Oversampling ratio for samples, max 2 (default 1)")
	flagPan           = flag.Int("pan", 128, "Default pan position (0 to 256)")
	flagStart         = flag.Int("start", 0, "Song position at which to start playback")
	flagVerbose       = flag.Bool("v", false, "Verbose output")
)

func main() {
	log.SetFlags(0)
	flag.Parse()

	interp, ok := mod.InterpolationFromName[*flagInterpolation]
	if !ok {
		log.Fatalf("Unknown interpolation: %s\n", *flagInterpolation)
	}

	file, err := os.Open(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	//nolint:errcheck // reading only, don't care about the error
	defer file.Close()

	modSong, err := mod.DecodeMod(file, *flagOversample)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("%2s %-25s %-8s\n", "#", "Name", "Finetune")
	for i, inst := range modSong.Instruments {
		fmt.Printf("%2d %-25s %-8d\n", i, inst.Name, inst.Finetune)
	}

	playerOpt := &mod.PlayerOptions{
		DefaultPan:    *flagPan,
		Interpolation: interp,
	}
	// if *flagOutPath != "" {
	// 	playerOpt.NoGainLimit = true
	// }
	player, err := mod.NewPlayer(modSong, outputSampleRate, playerOpt)
	if err != nil {
		log.Fatal(err)
	}
	if *flagVerbose {
		player.SetLogger(func(m string, a ...any) {
			fmt.Printf(m, a...)
		})
	}

	if *flagStart != 0 {
		if err := player.Seek(*flagStart, 0); err != nil {
			log.Fatal(err)
		}
	}

	if *flagOutPath != "" {
		f, err := os.Create(*flagOutPath)
		if err != nil {
			log.Fatalf("Failed to create file '%s': %s", *flagOutPath, err)
		}
		//nolint:errcheck // this is a duplicate close, there's one after the writes -- this handles early exit
		defer f.Close()

		w, err := wave.NewWriter(f, wave.Format{
			SampleType:    wave.SampleTypePCM,
			Channels:      2,
			SampleRate:    outputSampleRate,
			BitsPerSample: 16,
		})
		if err != nil {
			log.Fatal(err)
		}
		defer func() {
			if err := w.Close(); err != nil {
				log.Fatal(err)
			}
		}()

		buf := [][]float32{
			make([]float32, outputSampleRate*256),
			make([]float32, outputSampleRate*256),
		}
		i16Buf := make([]int16, outputSampleRate*256*2)
		for {
			n, err := player.Process(buf)

			if n != 0 {
				i16Buf = i16Buf[:0]
				for i := range n {
					for _, b := range buf {
						s := b[i]
						if s < -1.0 {
							s = -1.0
						} else if s > 1.0 {
							s = 1.0
						}
						i16Buf = append(i16Buf, int16(s*32767))
					}
				}
				if err := w.WriteI16(i16Buf); err != nil {
					log.Fatal(err)
				}
			}

			if errors.Is(err, mod.ErrEndOfSong) {
				break
			} else if err != nil {
				log.Fatal(err)
			}
		}
		// The file is closed by the wave writer (TODO: it shouldn't)
		// if err := f.Close(); err != nil {
		// 	log.Fatal(err)
		// }
		return
	}

	engine := NewEngine(player)
	if err := engine.Start(); err != nil {
		log.Fatal(err)
	}
	defer engine.Stop()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)
	select {
	case <-engine.errChan:
		// println("done")
	case <-sigCh:
		// println("stop signal")
	}
}
