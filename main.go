package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/gordonklaus/portaudio"
	"github.com/samuel/go-wave/wave"
	"github.com/samuel/gomod/mod"
)

var (
	flagInterpolation = flag.String("inter", "linear", "Interpolation (zerohold, linear, hermite, optimal)")
	flagOutPath       = flag.String("o", "", "Write to a wav file instead of playing through sound device")
	flagOversample    = flag.Int("oversample", 1, "Oversampling ratio for samples, max 2 (default 1)")
	flagStart         = flag.Int("start", 0, "Pattern at which to start playback")
	flagVerbose       = flag.Bool("v", false, "Verbose output")
)

func main() {
	log.SetFlags(0)
	flag.Parse()

	interp, ok := mod.InterpolationFromName[*flagInterpolation]
	if !ok {
		log.Fatalf("Unknown interpolation: %s\n", *flagInterpolation)
	}

	// box := tview.NewBox().SetBorder(true).SetTitle("Hello, world!")
	// if err := tview.NewApplication().SetRoot(box, true).Run(); err != nil {
	// 	panic(err)
	// }

	// app := tview.NewApplication()
	// table := tview.NewTable().
	// 	SetBorders(true)
	// lorem := strings.Split("Lorem ipsum dolor sit amet, consetetur sadipscing elitr, sed diam nonumy eirmod tempor invidunt ut labore et dolore magna aliquyam erat, sed diam voluptua. At vero eos et accusam et justo duo dolores et ea rebum. Stet clita kasd gubergren, no sea takimata sanctus est Lorem ipsum dolor sit amet. Lorem ipsum dolor sit amet, consetetur sadipscing elitr, sed diam nonumy eirmod tempor invidunt ut labore et dolore magna aliquyam erat, sed diam voluptua. At vero eos et accusam et justo duo dolores et ea rebum. Stet clita kasd gubergren, no sea takimata sanctus est Lorem ipsum dolor sit amet.", " ")
	// cols, rows := 10, 40
	// word := 0
	// for r := 0; r < rows; r++ {
	// 	for c := 0; c < cols; c++ {
	// 		color := tcell.ColorWhite
	// 		if c < 1 || r < 1 {
	// 			color = tcell.ColorYellow
	// 		}
	// 		table.SetCell(r, c,
	// 			tview.NewTableCell(lorem[word]).
	// 				SetTextColor(color).
	// 				SetAlign(tview.AlignCenter))
	// 		word = (word + 1) % len(lorem)
	// 	}
	// }
	// table.Select(0, 0).SetFixed(1, 1).SetDoneFunc(func(key tcell.Key) {
	// 	if key == tcell.KeyEscape {
	// 		app.Stop()
	// 	}
	// 	if key == tcell.KeyEnter {
	// 		table.SetSelectable(true, true)
	// 	}
	// }).SetSelectedFunc(func(row int, column int) {
	// 	table.GetCell(row, column).SetTextColor(tcell.ColorRed)
	// 	table.SetSelectable(false, false)
	// })
	// if err := app.SetRoot(table, true).SetFocus(table).Run(); err != nil {
	// 	panic(err)
	// }

	// 	file, err := os.Open("2nd_pm.s3m")
	// 	if err != nil {
	// 		log.Fatal(err)
	// 	}
	// 	defer file.Close()

	// 	if err = gomod.LoadS3M(file); err != nil {
	// 		log.Fatal(err)
	// 	}

	// GSLINGER - unsupported effects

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

	player, err := mod.NewPlayer(modSong, outputSampleRate, interp)
	if err != nil {
		log.Fatal(err)
	}
	if *flagVerbose {
		player.SetLogger(func(m string, a ...any) {
			fmt.Printf(m, a...)
		})
	}

	if *flagStart != 0 {
		player.Seek(*flagStart, 0)
	}

	if *flagOutPath != "" {
		f, err := os.Create(*flagOutPath)
		if err != nil {
			log.Fatalf("Failed to create file '%s': %s", *flagOutPath, err)
		}
		//nolint:errcheck // this is a duplicate close, there's one after the writes -- this handles early exit
		defer f.Close()

		w, err := wave.NewWriter(f, wave.SampleTypePCM, 2, outputSampleRate, 16)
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
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
		return
	}

	if err := portaudio.Initialize(); err != nil {
		log.Fatal(err)
	}
	//nolint:errcheck
	defer portaudio.Terminate()

	engine := &Engine{
		done:    make(chan error),
		source:  player,
		errChan: make(chan error, 1),
	}
	if err := engine.Start(); err != nil {
		log.Fatal(err)
	}
	//nolint:errcheck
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
