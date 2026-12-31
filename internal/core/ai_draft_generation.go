package core

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

func (s *Service) generateAIDraft(ctx context.Context, job AIJob) {
	cfg, master, enabled, err := s.AIModuleState(ctx)
	if err != nil || !master || !enabled || cfg.APIKey == "" || cfg.Model == "" {
		return
	}
	chatSet, err := s.GetAIChatSetting(ctx, job.AccountID, job.ChatID)
	if err != nil || !chatSet.Enabled {
		return
	}
	if s.aiDraftExists(ctx, job.AccountID, job.ChatID, job.Message.ID) {
		return
	}
	mode := aiEffectiveMode(chatSet)
	if chatSet.triggersInvalid {
		s.aiEvent(ctx, job.AccountID, job.ChatID, "trigger", "warn", "skip=invalid_triggers")
		return
	}
	eval := chatSet.Triggers.Evaluate(s.aiTriggerInput(ctx, job))
	if !eval.Allow {
		s.aiEvent(ctx, job.AccountID, job.ChatID, "trigger", "warn", "skip="+eval.SkipReason)
		return
	}
	if eval.Delay > 0 {
		if !aiWaitDelay(ctx, eval.Delay) {
			return
		}
		// Re-check state after the delay: the module or chat may have changed.
		cfg, master, enabled, err = s.AIModuleState(ctx)
		if err != nil || !master || !enabled || cfg.APIKey == "" || cfg.Model == "" {
			return
		}
		chatSet, err = s.GetAIChatSetting(ctx, job.AccountID, job.ChatID)
		if err != nil || !chatSet.Enabled {
			return
		}
		if s.aiDraftExists(ctx, job.AccountID, job.ChatID, job.Message.ID) {
			return
		}
		mode = aiEffectiveMode(chatSet)
	}
	if mode == aiModeLearn {
		s.aiEvent(ctx, job.AccountID, job.ChatID, "learn", "ok",
			fmt.Sprintf("message=%s chars=%d", job.Message.ID, len([]rune(strings.TrimSpace(job.Message.Text)))))
		return
	}
	// Deterministic safety gate: prompt injection, cross-chat data extraction
	// and generic tasks addressed to the assistant never reach the model.
	if verdict := assistant.InspectCustomerMessage(job.Message.Text); verdict.Blocked {
		s.aiEvent(ctx, job.AccountID, job.ChatID, "guard", "warn",
			fmt.Sprintf("blocked=%s reason=%s", verdict.Category, verdict.Reason))
		return
	}
	// Bare links without a question carry no actionable request; ignoring them
	// avoids noisy escalation DMs to the owner.
	if !aiMessageHasImage(job.Message) && assistant.IsLinkOnlyMessage(job.Message.Text) {
		s.aiEvent(ctx, job.AccountID, job.ChatID, "decision", "ignore", "reason=link_only")
		return
	}
	if chatSet.ModelOverride != "" {
		cfg.Model = chatSet.ModelOverride
	}
	modelUsed := cfg.Model
	start := time.Now()
	if aiMessageHasImage(job.Message) {
		if note, warn := s.aiEnrichVision(ctx, cfg, job); note != "" {
			job.VisionNote = note
		} else if warn != "" {
			s.aiEvent(ctx, job.AccountID, job.ChatID, "vision", "warn", warn)
		}
	}
	if strings.TrimSpace(job.VisionNote) != "" {
		if verdict := assistant.InspectCustomerMessage(job.Message.Text + "\n" + job.VisionNote); verdict.Blocked {
			s.aiEvent(ctx, job.AccountID, job.ChatID, "guard", "warn",
				fmt.Sprintf("blocked=%s source=vision reason=%s", verdict.Category, verdict.Reason))
			return
		}
	}
	history, transcript, knownHistory := s.aiLoadAssistantHistoryFor(ctx, job.AccountID, job.ChatID, job.Message.ID, job.Message, 24, 6000)
	built, knownText, checkedList := s.aiBuildAssistantPromptWith(ctx, cfg, chatSet, job, history, transcript, knownHistory, aiPromptExtra{})
	checkedText := aiCheckedTextFrom(built, checkedList)
	msgs := []ai.Message{
		{Role: "system", Content: built.System},
		{Role: "user", Content: built.User},
	}
	providerCtx, cancel := context.WithTimeout(ctx, aiProviderTimeout)
	text, usage, attempts, perr := s.aiCompleteDecision(providerCtx, cfg, ai.SessionIDFor(job.AccountID, job.ChatID), job.AccountID, job.ChatID, msgs)
	cancel()
	for i := 0; i < attempts; i++ {
		s.aiBumpDaily(ctx, job.AccountID, "requests", 0)
	}
	latencyMs := int(time.Since(start).Milliseconds())
	if perr != nil {
		msg := sanitizeAIText(perr.Error(), cfg.APIKey)
		s.aiBumpDaily(ctx, job.AccountID, "errors", 0)
		s.aiEvent(ctx, job.AccountID, job.ChatID, "generation", "error", fmt.Sprintf("attempts=%d %s", attempts, msg))
		slog.Warn("ai generation failed", "account", job.AccountID, "chat", job.ChatID, "attempts", attempts, "error", msg)
		return
	}
	decision, derr := assistant.ParseDecision(text, assistant.ValidationContext{
		Sources:   built.Sources,
		KnownText: knownText,
	})
	if derr != nil {
		msg := sanitizeAIText(derr.Error(), cfg.APIKey)
		s.aiBumpDaily(ctx, job.AccountID, "errors", 0)
		s.aiEvent(ctx, job.AccountID, job.ChatID, "decision", "error", msg)
		slog.Warn("ai decision rejected", "account", job.AccountID, "chat", job.ChatID, "error", msg)
		if !aiDecisionErrorRecoverable(derr) {
			return
		}
		// A grounding-rejected or technical-leak first decision is not shown to the
		// customer: hand it to the agent investigation stage as an escalation so it
		// can pull fresh knowledge, GitHub code, site guides and history findings and
		// either answer cleanly or escalate to the owner with the investigation
		// summary.
		decision = assistant.Decision{Action: assistant.ActionEscalate, Reason: "first attempt rejected: " + msg}
	} else {
		decision = assistant.ApplyPolicy(decision, assistant.Policy{
			Mode:              mode,
			MinAutoConfidence: assistant.DefaultMinAutoConfidence,
			RequireFacts:      true,
			HasFacts:          len(built.Sources) > 0,
			MaxReplyQuestions: 2,
		})
	}

	// Reply verification stage: every proposed reply must pass the deterministic
	// decision system before it can be sent. A rejected reply is either reworked
	// once with the concrete reason or stored as a blocked draft that is never
	// auto-sent and cannot be approved. Normal replies pass with zero extra calls.
	verifyPolicy := aiVerifyPolicyFromConfig(cfg)
	var verifyRes assistant.VerificationResult
	if decision.Action == assistant.ActionReply && verifyPolicy.Enabled {
		verifyRes = assistant.VerifyReply(decision.Reply, assistant.ValidationContext{
			Sources:   built.Sources,
			KnownText: knownText,
		}, verifyPolicy)
		if !verifyRes.OK() && cfg.VerifyRework {
			reworkMsgs := make([]ai.Message, 0, len(msgs)+2)
			reworkMsgs = append(reworkMsgs, msgs...)
			reworkMsgs = append(reworkMsgs,
				ai.Message{Role: "assistant", Content: text},
				ai.Message{Role: "user", Content: fmt.Sprintf("The proposed reply was rejected by the reply verification stage: %s. Return a corrected decision JSON that fixes this problem. Use only the provided sources and keep the customer reply safe, grounded and concise.", verifyRes.Reason)},
			)
			rctx, rcancel := context.WithTimeout(ctx, aiProviderTimeout)
			rtext, rusage, rattempts, rerr := s.aiCompleteDecision(rctx, cfg, ai.SessionIDFor(job.AccountID, job.ChatID), job.AccountID, job.ChatID, reworkMsgs)
			rcancel()
			for i := 0; i < rattempts; i++ {
				s.aiBumpDaily(ctx, job.AccountID, "requests", 0)
			}
			attempts += rattempts
			if rerr == nil {
				if rd, rderr := assistant.ParseDecision(rtext, assistant.ValidationContext{Sources: built.Sources, KnownText: knownText}); rderr == nil {
					rd = assistant.ApplyPolicy(rd, assistant.Policy{
						Mode:              mode,
						MinAutoConfidence: assistant.DefaultMinAutoConfidence,
						RequireFacts:      true,
						HasFacts:          len(built.Sources) > 0,
						MaxReplyQuestions: 2,
					})
					if rd.Action != assistant.ActionReply {
						decision = rd
					} else if rv := assistant.VerifyReply(rd.Reply, assistant.ValidationContext{Sources: built.Sources, KnownText: knownText}, verifyPolicy); rv.OK() {
						decision = rd
						verifyRes = rv
						usage.PromptTokens += rusage.PromptTokens
						usage.CompletionTokens += rusage.CompletionTokens
						usage.CachedTokens += rusage.CachedTokens
						usage.TotalTokens += rusage.TotalTokens
					}
				}
			}
		}
	}

	agentOut := s.aiRunAgentStage(ctx, aiAgentStageInput{
		cfg: cfg, chatSet: chatSet, job: job, mode: mode,
		verifyPolicy: verifyPolicy, decision: decision, verify: verifyRes,
		built: built, known: knownText, checkedText: checkedText, checked: checkedList,
		history: history, transcript: transcript, knownHistory: knownHistory,
		usage: usage, attempts: attempts,
		complete: func(cctx context.Context, msgs []ai.Message) (string, ai.Usage, int, error) {
			return s.aiCompleteDecision(cctx, cfg, ai.SessionIDFor(job.AccountID, job.ChatID), job.AccountID, job.ChatID, msgs)
		},
		emitEvents: true, live: true,
	})
	decision, verifyRes, built, knownText, checkedText, checkedList, usage, attempts =
		agentOut.Decision, agentOut.Verify, agentOut.Built, agentOut.Known, agentOut.CheckedText, agentOut.Checked, agentOut.Usage, agentOut.Attempts

	base := s.aiDraftBase(job, cfg, modelUsed)
	base.Decision = decision.Action
	base.Reason = decision.Reason
	base.Confidence = decision.Confidence
	base.Evidence = decision.Evidence
	base.TokensIn = usage.PromptTokens
	base.TokensOut = usage.CompletionTokens
	base.LatencyMs = int(time.Since(start).Milliseconds())
	if decision.Action == assistant.ActionReply && verifyPolicy.Enabled {
		base.VerifyStatus = verifyRes.Status
		base.VerifyReason = verifyRes.Reason
		base.VerifyChecks = verifyRes.Checks
	}

	switch decision.Action {
	case assistant.ActionIgnore:
		s.aiEvent(ctx, job.AccountID, job.ChatID, "decision", "ignore",
			fmt.Sprintf("reason=%s confidence=%.2f", truncateAIText(decision.Reason, 160), decision.Confidence))
		return
	case assistant.ActionEscalate:
		base.Status = "escalated"
		base.DraftText = ""
		if err := s.aiInsertDraft(ctx, base); err != nil {
			s.aiEvent(ctx, job.AccountID, job.ChatID, "draft_store", "error", sanitizeAIText(err.Error(), cfg.APIKey))
			return
		}
		s.aiEvent(ctx, job.AccountID, job.ChatID, "escalation", "ok",
			fmt.Sprintf("draft=%s confidence=%.2f reason=%s", base.ID, base.Confidence, truncateAIText(decision.Reason, 140)))
		d, _ := s.GetAIDraft(ctx, base.ID)
		s.aiNotifyEscalation(ctx, d, mode, checkedText, agentOut.Summary)
		if s.aiSentryEnabledForChat(ctx, job.AccountID, job.ChatID, chatSet.SentryEnabled) {
			s.aiSentryAutoNotifyOnEscalation(ctx, d, job.Message.Text)
		}
		if s.aiFortenlogEnabledForChat(ctx, job.AccountID, job.ChatID, chatSet.FortenLogEnabled) {
			s.aiFortenlogAutoNotifyOnEscalation(ctx, d, job.Message.Text)
		}
		return
	case assistant.ActionReply:
		if verifyPolicy.Enabled && !verifyRes.OK() {
			base.Status = "blocked"
			base.DraftText = decision.Reply
			base.Auto = false
			base.Error = verifyRes.Reason
			if err := s.aiInsertDraft(ctx, base); err != nil {
				s.aiEvent(ctx, job.AccountID, job.ChatID, "draft_store", "error", sanitizeAIText(err.Error(), cfg.APIKey))
				return
			}
			s.aiBumpDaily(ctx, job.AccountID, "errors", 0)
			s.aiEvent(ctx, job.AccountID, job.ChatID, "verify", "warn",
				fmt.Sprintf("draft=%s status=revise reason=%s", base.ID, truncateAIText(verifyRes.Reason, 220)))
			d, _ := s.GetAIDraft(ctx, base.ID)
			s.aiNotifyVerifyBlocked(ctx, d, checkedText, agentOut.Summary)
			return
		}
		base.Status = "pending"
		base.DraftText = decision.Reply
		auto := mode == aiApprovalModeAuto
		base.Auto = auto
		if err := s.aiInsertDraft(ctx, base); err != nil {
			s.aiEvent(ctx, job.AccountID, job.ChatID, "draft_store", "error", sanitizeAIText(err.Error(), cfg.APIKey))
			return
		}
		s.aiBumpDaily(ctx, job.AccountID, "drafts", 0)
		s.aiEvent(ctx, job.AccountID, job.ChatID, "decision", "ok",
			fmt.Sprintf("action=reply confidence=%.2f evidence=%s", decision.Confidence, strings.Join(decision.Evidence, ",")))
		s.aiEvent(ctx, job.AccountID, job.ChatID, "generation", "ok",
			fmt.Sprintf("draft=%s model=%s attempts=%d latency_ms=%d", base.ID, modelUsed, attempts, latencyMs))
		d, _ := s.GetAIDraft(ctx, base.ID)
		if auto {
			if _, serr := s.aiSendDraft(ctx, base.ID, "ai-auto", true); serr != nil {
				slog.Warn("ai auto-send failed", "draft", base.ID, "error", serr)
			}
			return
		}
		s.aiNotifyDraft(ctx, d, false)
	}
}

// aiDecisionErrorRecoverable reports whether a rejected model decision can be
// retried by the agent investigation stage instead of failing closed. Grounding
// rejections and replies that leak technical internals can be resolved by fresh
// knowledge, docs, GitHub code, site guides or shared history findings;
// malformed JSON and other validation errors stay fatal.
func aiDecisionErrorRecoverable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "ungrounded") || strings.Contains(msg, "technical internals")
}
