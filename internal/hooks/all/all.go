// Package all 汇总导入全部 hooks 实现包（各包在 init() 里注册自己）。
// 新增包时在这里加一行 import；已有包**不需要**改本文件。
package all

import (
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/bash_content_guard"          // bash-content-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/consistency_grep_guard"      // consistency-grep-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/correction_closure_nudge"    // correction-closure-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/credential_regex_guard"      // credential-regex-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/delivery_reachability_guard" // delivery-reachability-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/deploy_preflight_guard"      // deploy-preflight-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/effect_verify_guard"         // effect-verify-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/exit_code_pipe_guard"        // exit-code-pipe-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/git_branch_guard"            // git-branch-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/go_lint_guard"               // go-lint-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/incident_ref_guard"          // incident-ref-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/index_sync_guard"            // index-sync-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/knowledge_backfill_nudge"    // knowledge-backfill-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/memory_rule_placement_nudge" // memory-rule-placement-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/mockey_gcflags_guard"        // mockey-gcflags-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/mr_marker_guard"             // mr-marker-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/mr_mergeable_nudge"          // mr-mergeable-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/mr_sha_guard"                // mr-sha-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/perf_selfcheck_guard"        // perf-selfcheck-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/pii_log_guard"               // pii-log-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/pipeline_green_guard"        // pipeline-green-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/pkg_test_coverage_guard"     // pkg-test-coverage-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/quality_gate_guard"          // quality-gate-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/review_agent_guard"          // review-agent-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/review_memory_nudge"         // review-memory-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/rule_reachability_guard"     // rule-reachability-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/self_retraction_guard"       // self-retraction-guard
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/stale_branch_answer_nudge"   // stale-branch-answer-nudge
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/switch_default_guard"        // switch-default-guard
)
