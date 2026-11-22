package captions

import "encoding/json"

type ASSSpec struct {
	Fontname        string  `json:"fontname"`
	Fontsize        float64 `json:"fontsize"`
	Bold            bool    `json:"bold"`
	Italic          bool    `json:"italic"`
	PrimaryColour   string  `json:"primary_colour"`
	SecondaryColour string  `json:"secondary_colour"`
	OutlineColour   string  `json:"outline_colour"`
	BackColour      string  `json:"back_colour"`
	Outline         float64 `json:"outline"`
	Shadow          float64 `json:"shadow"`
	Alignment       int     `json:"alignment"`
	MarginV         int     `json:"margin_v"`
	Effect          string  `json:"effect"`
	Uppercase       bool    `json:"uppercase"`
	WordsPerCue     int     `json:"words_per_cue"`
	Emoji           bool    `json:"emoji"`
}

type Template struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	SampleText string  `json:"sample_text"`
	CSSClass   string  `json:"css_class"`
	ASS        ASSSpec `json:"ass"`
}

// defaultSpec mirrors the .get() defaults in ai-clipper's _build_ass.
var defaultSpec = ASSSpec{
	Fontname: "Arial", Fontsize: 70, PrimaryColour: "&H00FFFFFF", SecondaryColour: "&H0000D7FF",
	OutlineColour: "&H00000000", BackColour: "&H80000000", Outline: 3, Shadow: 1,
	Alignment: 2, MarginV: 520, Effect: "karaoke", WordsPerCue: 2,
}

// fallback mirrors load_template_config's hard-coded karaoke-classic.
var fallback = Template{
	ID: "karaoke-classic", Name: "Karaoke Classic", CSSClass: "tpl-karaoke-classic",
	ASS: ASSSpec{
		Fontname: "Arial", Fontsize: 108, Bold: true, PrimaryColour: "&H00FFFFFF", SecondaryColour: "&H0099D334",
		OutlineColour: "&H00000000", BackColour: "&H80000000", Outline: 4, Shadow: 1, Alignment: 2,
		MarginV: 520, Effect: "karaoke", WordsPerCue: 3,
	},
}

func LoadTemplates(data []byte) ([]Template, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(raws))
	for _, r := range raws {
		t := Template{ASS: defaultSpec}
		if err := json.Unmarshal(r, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func Find(ts []Template, id string) Template {
	for _, t := range ts {
		if t.ID == id {
			return t
		}
	}
	return fallback
}

// MapFont replaces proprietary template fonts with the bundled OFL fonts.
func MapFont(name string) string {
	switch name {
	case "Courier New":
		return "Liberation Mono"
	case "Impact":
		return "Anton"
	default:
		return "Liberation Sans"
	}
}
