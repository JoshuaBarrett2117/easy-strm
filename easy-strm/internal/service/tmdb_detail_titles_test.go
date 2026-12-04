package service

import "testing"

func zhTranslation(field, value string) map[string]interface{} {
	return map[string]interface{}{"iso_639_1": "zh", "data": map[string]interface{}{field: value}}
}

func withTranslations(detail map[string]interface{}, items ...interface{}) map[string]interface{} {
	detail["translations"] = map[string]interface{}{"translations": items}
	return detail
}

func TestPickLocalizedTitles(t *testing.T) {
	cases := []struct {
		name                       string
		detail                     map[string]interface{}
		mediaType, fallback, fbOrg string
		wantTitle, wantOriginal    string
	}{
		{"电影取 title/original_title", map[string]interface{}{"title": "Inception", "original_title": "Inception"}, "movie", "fb", "", "Inception", "Inception"},
		{"剧集取 name/original_name", map[string]interface{}{"name": "Dark", "original_name": "Dark DE"}, "tv", "fb", "", "Dark", "Dark DE"},
		{"中文译名优先", withTranslations(map[string]interface{}{"title": "Inception", "original_title": "Inception"}, zhTranslation("title", "盗梦空间")), "movie", "", "", "盗梦空间", "Inception"},
		{"跳过非中文与空中文", withTranslations(map[string]interface{}{"name": "Dark"},
			map[string]interface{}{"iso_639_1": "en", "data": map[string]interface{}{"name": "Dark EN"}},
			zhTranslation("name", ""), "bad-entry", zhTranslation("name", "暗黑")), "tv", "", "", "暗黑", "暗黑"},
		{"剧集不读电影字段", map[string]interface{}{"title": "Wrong"}, "tv", "fb", "", "fb", "fb"},
		{"全空时互相补齐", map[string]interface{}{"original_title": "Org"}, "movie", "", "", "Org", "Org"},
		{"保留原始标题回退值", map[string]interface{}{}, "movie", "标题", "Original", "标题", "Original"},
		{"空详情空回退", map[string]interface{}{}, "movie", "", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, original := PickLocalizedTitles(tc.detail, tc.mediaType, tc.fallback, tc.fbOrg)
			if title != tc.wantTitle || original != tc.wantOriginal {
				t.Fatalf("got (%q,%q) want (%q,%q)", title, original, tc.wantTitle, tc.wantOriginal)
			}
		})
	}
}
