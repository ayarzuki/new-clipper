package llm

// FakeClips is ai-clipper's deterministic fake selection (35 s, 41 s, 55 s).
func FakeClips() []Clip {
	return []Clip{
		{
			ID: 1, Start: "00:00:00.000", End: "00:00:35.000", StartS: 0.0, EndS: 35.0, Duration: 35, DurationS: 35,
			Title:         "The 3 rules of great data pipelines",
			Hook:          "Stop building messy data pipelines today",
			Caption:       "Mastering modern data engineering comes down to 3 core principles. Are you following all 3? #dataengineering #bigdata",
			Hashtags:      []string{"#dataengineering", "#bigdata", "#python", "#coding"},
			ViralityScore: 88, Score: 88,
			Reason: "Clear listicle setup with actionable payoffs and strong hook.",
		},
		{
			ID: 2, Start: "00:00:40.000", End: "00:01:21.000", StartS: 40.0, EndS: 81.0, Duration: 41, DurationS: 41,
			Title:         "Why your ETL jobs fail at 3 AM",
			Hook:          "Every data engineer makes this fatal mistake",
			Caption:       "Why does PagerDuty always ring at 3 AM? Dead letter queues will save your sleep schedule. #dataengineering #cloud",
			Hashtags:      []string{"#dataengineering", "#cloud", "#softwaredeveloper", "#devops"},
			ViralityScore: 72, Score: 72,
			Reason: "Relatable developer pain point with concrete architectural solution.",
		},
		{
			ID: 3, Start: "00:01:25.000", End: "00:02:20.000", StartS: 85.0, EndS: 140.0, Duration: 55, DurationS: 55,
			Title:         "Never run full table scans for schema drift",
			Hook:          "Fix schema drift with one simple check",
			Caption:       "Stop running expensive full table scans just to catch schema drift. Enforce compatibility at the producer! #dataengineering",
			Hashtags:      []string{"#dataengineering", "#tech", "#sql", "#programming"},
			ViralityScore: 45, Score: 45,
			Reason: "High-signal performance optimization eliminating production outages.",
		},
	}
}
