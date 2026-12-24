package mtop

import "sort"

// findStringDeep 在嵌套发布响应中提取首个非空字符串：同一对象内按 keys 的先后顺序优先，
// 子对象按字段名排序遍历，保证同一响应每次得到相同结果。
func findStringDeep(value any, keys ...string) string {

	// walk 递归遍历 map 和数组，优先读取当前 map 的目标字段。
	var walk func(any) string
	walk = func(current any) string {
		// typed 是当前递归节点断言后的响应容器类型。
		switch typed := current.(type) {
		case map[string]any:
			// key 是按优先级排列的目标字段名。
			for _, key := range keys {
				// text 是当前目标字段规范化后的非空文本。
				if text := mtopString(typed[key]); text != "" {
					return text
				}
			}
			// names 是排序后的字段名，固定子树遍历顺序。
			names := make([]string, 0, len(typed))
			// name 是当前对象的字段名。
			for name := range typed {
				names = append(names, name)
			}
			sort.Strings(names)
			// name 是当前待递归查询的字段名。
			for _, name := range names {
				// text 是子树递归返回的首个非空文本。
				if text := walk(typed[name]); text != "" {
					return text
				}
			}
		case []any:
			// nested 是当前数组中待递归查询的元素。
			for _, nested := range typed {
				// text 是子元素递归返回的首个非空文本。
				if text := walk(nested); text != "" {
					return text
				}
			}
		}
		return ""
	}
	return walk(value)
}
