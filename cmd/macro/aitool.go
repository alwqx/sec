package macro

import (
	"github.com/alwqx/sec/aitool"
	"github.com/alwqx/sec/macroservice"
)

// AISource 返回宏观 AI 数据源，委托给 macroservice.AISource。
func AISource() aitool.MacroSource { return macroservice.AISource() }
