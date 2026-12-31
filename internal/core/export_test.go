package core

import (
	"context"

	"private-gateway/internal/adapters"
	"private-gateway/internal/assistant"
)

// RunAIGenerateForTest invokes the synchronous assistant pipeline for a job so
// external tests can exercise it without the background worker.
func (s *Service) RunAIGenerateForTest(ctx context.Context, job AIJob) {
	s.generateAIDraft(ctx, job)
}

// SanitizeAIKnowledgeForTest exposes the knowledge sanitizer to external tests.
func (s *Service) SanitizeAIKnowledgeForTest(ctx context.Context) (int, error) {
	return s.aiSanitizeKnowledge(ctx)
}

// AIRewriteLauncherDomainsForTest exposes the launcher domain rewriter to
// external tests.
func AIRewriteLauncherDomainsForTest(text string) (string, bool) {
	return aiRewriteLauncherDomains(text)
}

// CompactAIHistoryForTest exposes the history auto-compaction helper to external tests.
func CompactAIHistoryForTest(lines []assistant.HistoryLine, budget int) ([]assistant.HistoryLine, int) {
	return aiCompactHistory(lines, budget)
}

// AIEstimateTokensForTest exposes the token estimator used for history budgeting.
func AIEstimateTokensForTest(s string) int {
	return aiEstimateTokens(s)
}

// EnqueueAIForObservedForTest exposes the observed-message ingestion hook.
func (s *Service) EnqueueAIForObservedForTest(ctx context.Context, accountID string, msgs []adapters.Message) {
	s.enqueueAIForObserved(ctx, accountID, msgs)
}

// NextAIJobForTest returns the next queued generation job without blocking.
func (s *Service) NextAIJobForTest() (AIJob, bool) {
	select {
	case job := <-s.aiQueue:
		return job, true
	default:
		return AIJob{}, false
	}
}

// SaveMessagesForTest persists messages through the same path as adapter ingestion.
func (s *Service) SaveMessagesForTest(ctx context.Context, accountID, chatID string, msgs []adapters.Message) error {
	return s.saveMessages(ctx, accountID, chatID, msgs)
}

// LearnFromOwnerForTest runs the owner-learning pass synchronously.
func (s *Service) LearnFromOwnerForTest(ctx context.Context, accountID, chatID string) {
	s.aiLearnFromOwner(ctx, accountID, chatID)
}

// AIOwnerNotifyTargetForTest exposes owner notification routing.
func (s *Service) AIOwnerNotifyTargetForTest(ctx context.Context, accountID, chatID, connectionID string) (string, int64, string) {
	return s.aiOwnerNotifyTarget(ctx, accountID, chatID, connectionID)
}
