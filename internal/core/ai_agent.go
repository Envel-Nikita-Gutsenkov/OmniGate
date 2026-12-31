package core

import (
	"context"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

// AIAgentStep is one logged action of the bounded investigation stage. Steps
// are emitted as "agent_step" events in the live pipeline and returned to the
// dry-run simulator so the algorithm can be inspected and tuned offline.
type AIAgentStep struct {
	Round    int      `json:"round"`
	Tool     string   `json:"tool"`
	Status   string   `json:"status"`
	Hits     int      `json:"hits,omitempty"`
	New      int      `json:"new,omitempty"`
	Ms       int      `json:"ms,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Excerpts []string `json:"excerpts,omitempty"`
}

// aiAgentToolResult is the raw outcome of one investigation tool.
type aiAgentToolResult struct {
	Tool      string
	Status    string
	Hits      int
	Ms        int
	Detail    string
	Knowledge []assistant.PromptFact
	Docs      []assistant.PromptFact
	DocLabels []string
	Related   []assistant.HistoryLine
	Excerpts  []string
}

// aiPromptExtra carries per-round investigation results into prompt building
// without mutating the stable base prompt inputs.
type aiPromptExtra struct {
	Related        []assistant.HistoryLine
	AgentNote      string
	ExtraKnowledge []assistant.PromptFact
	ExtraDocs      []assistant.PromptFact
	ExtraChecked   []string
	Findings       []string
}

// aiAgentStageInput is everything the investigation stage needs from the
// caller's first attempt.
type aiAgentStageInput struct {
	cfg          ai.Config
	chatSet      AIChatSetting
	job          AIJob
	mode         string
	verifyPolicy assistant.VerifyPolicy
	decision     assistant.Decision
	verify       assistant.VerificationResult
	built        assistant.BuiltPrompt
	known        string
	checkedText  string
	checked      []string
	history      []assistant.HistoryLine
	transcript   string
	knownHistory string
	usage        ai.Usage
	attempts     int
	complete     func(ctx context.Context, msgs []ai.Message) (string, ai.Usage, int, error)
	emitEvents   bool
	live         bool
}

// aiAgentOutcome is the result of the investigation stage. When the stage does
// not run (or finds nothing new), the original decision/verify/prompt values
// are returned unchanged so the caller keeps its first-attempt outcome.
type aiAgentOutcome struct {
	Decision    assistant.Decision
	Verify      assistant.VerificationResult
	Built       assistant.BuiltPrompt
	Known       string
	CheckedText string
	Checked     []string
	Usage       ai.Usage
	Attempts    int
	Steps       []AIAgentStep
	Findings    []string
	Summary     string
	Ran         bool
	Answered    bool
	NewFindings int
	Rounds      int
	StopReason  string
}
