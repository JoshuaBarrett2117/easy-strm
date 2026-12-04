package service

// TMDB 详情标题选择：电影与剧集使用不同的字段名，优先取简体中文译名。
// 控制器（手动识别写缓存）与更名预览共用这一份规则，避免两处实现漂移。

const (
	tmdbMediaTypeTV       = "tv"
	tmdbChineseLanguageID = "zh"
)

// tmdbTitleFields 描述某种媒体类型在 TMDB 详情中的标题字段名。
type tmdbTitleFields struct {
	title         string
	originalTitle string
}

func titleFieldsFor(mediaType string) tmdbTitleFields {
	if mediaType == tmdbMediaTypeTV {
		return tmdbTitleFields{title: "name", originalTitle: "original_name"}
	}
	return tmdbTitleFields{title: "title", originalTitle: "original_title"}
}

// PickLocalizedTitles 从 TMDB 详情中选出展示标题与原始标题：
//  1. 详情自身的标题字段覆盖回退值；
//  2. 存在中文翻译时用中文标题覆盖展示标题；
//  3. 两者任一为空时互相补齐。
func PickLocalizedTitles(detail map[string]interface{}, mediaType, fallbackTitle, fallbackOriginalTitle string) (title, originalTitle string) {
	fields := titleFieldsFor(mediaType)
	title = firstNonEmpty(stringField(detail, fields.title), fallbackTitle)
	originalTitle = firstNonEmpty(stringField(detail, fields.originalTitle), fallbackOriginalTitle)
	title = firstNonEmpty(chineseTranslationTitle(detail, fields.title), title)

	if title == "" {
		title = originalTitle
	}
	if originalTitle == "" {
		originalTitle = title
	}
	return title, originalTitle
}

// chineseTranslationTitle 返回 translations.translations 中第一条中文且标题非空的译名。
func chineseTranslationTitle(detail map[string]interface{}, titleField string) string {
	translations, _ := detail["translations"].(map[string]interface{})
	items, _ := translations["translations"].([]interface{})
	for _, item := range items {
		entry, ok := item.(map[string]interface{})
		if !ok || stringField(entry, "iso_639_1") != tmdbChineseLanguageID {
			continue
		}
		data, _ := entry["data"].(map[string]interface{})
		if value := stringField(data, titleField); value != "" {
			return value
		}
	}
	return ""
}

func stringField(values map[string]interface{}, key string) string {
	value, _ := values[key].(string)
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
