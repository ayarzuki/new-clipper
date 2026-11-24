// fakewhispercli mimics `whisper-cli ... -oj -of <base>`: it writes <base>.json.
package main

import (
	"os"
)

func main() {
	base := ""
	for i, a := range os.Args {
		if a == "-of" && i+1 < len(os.Args) {
			base = os.Args[i+1]
		}
	}
	if base == "" {
		os.Stderr.WriteString("missing -of")
		os.Exit(2)
	}
	out := `{"result":{"language":"id"},"transcription":[` +
		`{"offsets":{"from":0,"to":300},"text":" Halo"},{"offsets":{"from":300,"to":350},"text":","},` +
		`{"offsets":{"from":400,"to":900},"text":" semua"}]}`
	if err := os.WriteFile(base+".json", []byte(out), 0o644); err != nil {
		os.Exit(1)
	}
}
