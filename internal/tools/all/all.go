// Package all 汇总导入全部 tools 实现包（各包在 init() 里注册自己）。
// 新增包时在这里加一行 import；已有包**不需要**改本文件。
package all

import (
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/agent_eval"             // agent-eval
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/devflow_metrics"        // devflow-metrics
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/hook_feedback"          // hook-feedback
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/knowledge_evidence"     // knowledge-evidence
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/knowledge_map"          // knowledge-map
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/knowledge_mrs"          // knowledge-mrs
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/review_accuracy_stats"  // review-accuracy-stats
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/review_accuracy_weekly" // review-accuracy-weekly
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/review_code_diff"       // review-code-diff
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/review_extract"         // review-extract
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/review_standards_route" // review-standards-route
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/spec_reachability"      // spec-reachability
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/tool_ref_verify"        // tool-ref-verify
)
