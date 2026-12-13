package config

import "time"

// Default returns a policy with every default of §7.1 and §22.4.2. Keys without a default
// ("—" in the tables) stay empty and are reported as missing by validation.
func Default() Policy {
	return Policy{
		Runtime: Runtime{
			Mode:            ModeDryRun,
			ScanInterval:    Duration(60 * time.Second),
			StableAfter:     Duration(30 * time.Second),
			MaxFilesPerRun:  50,
			MaxFileSizeMB:   100,
			MaxMovesPerHour: 60,
			CircuitBreaker:  CircuitBreaker{ConsecutiveErrors: 5},
			MinFreeDiskMB:   2048,
		},
		Control:        Control{Socket: "/usr/local/var/tidysafe/control.sock"},
		FileTypes:      []string{"pdf", "jpeg", "png", "tiff", "heic"},
		IgnorePatterns: []string{`^\.`, `\.(part|tmp|crdownload)$`, `^~\$`},
		Extraction: Extraction{
			Timeout:         Duration(60 * time.Second),
			PDFTextMinChars: 80,
			OCR:             OCR{Enabled: true, Languages: []string{"deu", "eng"}, MaxPages: 10, DPI: 300},
			TextHeadChars:   2000,
			DateWindow:      DateWindow{PastYears: 20, FutureDays: 31},
		},
		Accounts: map[string]string{},
		Classification: Classification{
			ArchiveMatch: ArchiveMatch{Enabled: true, MinIssuerChars: 5, AmbiguityLookbackDays: 760},
			LLM: LLM{
				Enabled:         true,
				Provider:        "ollama",
				Endpoint:        "http://127.0.0.1:11434",
				DisableThinking: true,
				MaxTokens:       512,
				Temperature:     0,
				Seed:            42,
				NumCtx:          8192,
				Timeout:         Duration(120 * time.Second),
				MaxInputChars:   6000,
				AutoFile:        AutoFile{Enabled: false, MinConfidence: 0.85, Categories: []string{}, MinPriorApprovals: 3},
			},
		},
		UI: UI{
			Bind:          "127.0.0.1:8484",
			Username:      "admin",
			Timezone:      "Europe/Zurich",
			MaskSensitive: true,
			SSHHost:       "tidysafe-admin",
			Since:         Since{MaxRows: 500, RefreshSeconds: 60},
			API:           API{Enabled: true, RateLimitPerHour: 60},
		},
		ArchiveSync: ArchiveSync{
			Enabled:         true,
			Interval:        Duration(15 * time.Minute),
			Learn:           true,
			MaxMissingRatio: 0.2,
			IgnorePatterns:  []string{`^Thumbs\.db$`, `^desktop\.ini$`, `^~\$`, `^\.DS_Store$`, `^\._`},
		},
		Attention: Attention{
			ArchiveUnavailableAfter: Duration(15 * time.Minute),
			LLMUnavailableAfter:     Duration(time.Hour),
			ReviewOlderThan:         Duration(168 * time.Hour),
		},
		Ingest: Ingest{
			Enabled:            true,
			DoneSubdir:         "_ingested",
			ScanInterval:       Duration(30 * time.Second),
			StableAfter:        Duration(60 * time.Second),
			MaxFilesPerScan:    50,
			NotDownloadedAfter: Duration(2 * time.Hour),
			HeartbeatInterval:  Duration(5 * time.Minute),
			StaleAfter:         Duration(15 * time.Minute),
		},
	}
}
