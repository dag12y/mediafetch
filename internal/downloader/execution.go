package downloader

import (
	"context"
	"time"
)

type DownloadPhase string

const (
	PhasePreparing      DownloadPhase = "preparing"
	PhaseDownloading    DownloadPhase = "downloading"
	PhasePostprocessing DownloadPhase = "postprocessing"
	PhaseCancelling     DownloadPhase = "cancelling"
	PhaseCancelled      DownloadPhase = "cancelled"
	PhaseCompleted      DownloadPhase = "completed"
	PhaseFailed         DownloadPhase = "failed"
)

type StreamKind string

const (
	StreamUnknown  StreamKind = "unknown"
	StreamVideo    StreamKind = "video"
	StreamAudio    StreamKind = "audio"
	StreamCombined StreamKind = "combined"
)

// ProgressEvent contains parsed progress data; display code must sanitize any text fields.
type ProgressEvent struct {
	Phase               DownloadPhase
	Stream              StreamKind
	FormatID            string
	DownloadedBytes     int64
	TotalBytes          *int64
	TotalIsEstimate     bool
	Percent             *float64
	SpeedBytesPerSecond *float64
	ETA                 *time.Duration
	Message             string
}

// DownloadResult reports the final output only after yt-dlp exits successfully.
type DownloadResult struct {
	OutputPath string
	SizeBytes  int64
	SizeKnown  bool
	StartedAt  time.Time
	FinishedAt time.Time
}

type ProgressReporter func(ProgressEvent)

// Executor runs a prevalidated plan and reports lifecycle/progress updates.
// Implementations must execute plan.Executable and plan.Args directly, not plan.Preview.
type Executor interface {
	Execute(context.Context, ExecutionPlan, ProgressReporter) (DownloadResult, error)
}
