package asr

import (
	"context"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// Fake returns ai-clipper's deterministic 150 s data-engineering script.
type Fake struct{}

func (Fake) Name() string             { return "fake" }
func (Fake) MaxChunkSeconds() float64 { return 1e9 }

var fakeScript = []struct {
	start, end float64
	text       string
}{
	{0.0, 4.5, "Welcome back. Today we're diving into the fundamental rules of great data pipelines."},
	{4.5, 10.0, "Rule number one is dead simple: never mutate your raw incoming stream."},
	{10.0, 18.0, "Rule number two: every single transformation DAG must be completely idempotent."},
	{18.0, 27.0, "If a pipeline worker fails halfway through, re-running it should yield the exact same state without duplicate records."},
	{27.0, 35.0, "Follow these three rules and your pipelines will survive any massive scale spike."},
	{35.0, 40.0, "Now let's switch gears and examine what happens when things break down in production."},
	{40.0, 52.0, "It is 3 AM, PagerDuty goes off, and your ETL pipeline just choked on malformed payload data."},
	{52.0, 64.0, "Most junior engineers make the mistake of hardcoding blind retry backoff without dead letter queues."},
	{64.0, 73.0, "When an unparsed JSON payload hits the sink, the whole consumer group stalls and lag explodes into millions."},
	{73.0, 81.0, "Route poisonous records to a dead letter topic immediately to keep moving, and alert the data steward asynchronously."},
	{81.0, 85.0, "Let's touch on one final quick optimization for schema validation."},
	{85.0, 98.0, "Stop running expensive full table scans just to catch unexpected schema drift across billions of rows."},
	{98.0, 112.0, "Use an Avro schema registry with forward compatibility checks at producer time and fail fast before ingestion."},
	{112.0, 126.0, "Enforcing schemas at write time eliminates seventy percent of downstream pipeline outages entirely."},
	{126.0, 140.0, "That wraps up our architecture deep dive for today. Follow for more reliable data engineering insights."},
	{140.0, 150.0, "Check out the links in the description for sample repository code and architecture blueprints."},
}

func (Fake) Transcribe(ctx context.Context, audioPath, lang string) (Result, error) {
	res := Result{AudioSeconds: 150, Language: "en"}
	for _, s := range fakeScript {
		words := strings.Fields(s.text)
		dt := (s.end - s.start) / float64(len(words))
		ws := make([]transcript.Word, len(words))
		for i, w := range words {
			ws[i] = transcript.Word{
				Word:  w,
				Start: timecode.Round2(s.start + float64(i)*dt),
				End:   timecode.Round2(s.start + float64(i+1)*dt),
			}
		}
		res.Segments = append(res.Segments, transcript.Sentence{Start: s.start, End: s.end, Text: s.text, Words: ws})
	}
	return res, nil
}
