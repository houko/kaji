package locales

import (
	"os"
	"strings"
	"testing"
)

// TestChineseUsesOneWordForEachThing keeps words out of the Chinese texts that were replaced by the one the rest of the app uses.
func TestChineseUsesOneWordForEachThing(t *testing.T) {
	data, err := os.ReadFile("zh-Hans.yaml")
	if err != nil {
		t.Fatal(err)
	}
	key := ""
	for line := range strings.Lines(string(data)) {
		text, isText := strings.CutPrefix(line, "  message:")
		if !isText {
			if !strings.HasPrefix(line, " ") {
				key = strings.TrimRight(line, ":\n")
			}
			continue
		}
		for retired, word := range map[string]string{"提供方": "提供商", "服务商": "提供商", "子代理": "子智能体", "集群": "蜂群", "工作树": "worktree", "拉取请求": "Pull Request"} {
			if strings.Contains(text, retired) {
				t.Errorf("%s says %s, the rest of the app %s", key, retired, word)
			}
		}
	}
}
