// Package all 汇总导入全部 checks 实现包（各包在 init() 里注册自己）。
// 新增包时在这里加一行 import；已有包**不需要**改本文件。
package all

import (
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/agent_review_check"       // agent-review-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/author_voice_check"       // author-voice-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/deny_words_check"         // deny-words-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/diagram_check"            // diagram-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/failure_regression_check" // failure-regression-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/frontmatter_schema_check" // frontmatter-schema-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/knowledge_anchor_check"   // knowledge-anchor-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/knowledge_impact_check"   // knowledge-impact-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/link_check"               // link-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/local_path_check"         // local-path-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/prose_length_check"       // prose-length-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/registry_check"           // registry-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/secret_scan"              // secret-scan
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/skills_registry_check"    // skills-registry-check
	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/table_check"              // table-check
)
