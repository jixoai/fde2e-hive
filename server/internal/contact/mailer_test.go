package contact

import (
	"strings"
	"testing"
	"time"
)

func notificationFixture(t *testing.T, input SubmitInput) Submission {
	t.Helper()
	norm, err := Normalize(input)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	payload, payloadErr := norm.Payload()
	if payloadErr != nil {
		t.Fatalf("Payload: %v", payloadErr)
	}
	return Submission{
		ID:          "11111111-1111-4111-8111-111111111111",
		Source:      "form",
		Company:     norm.Company,
		Industry:    norm.Industry,
		ContactName: norm.ContactName,
		Contact:     norm.Contact,
		Payload:     payload,
		Status:      StatusNew,
		CreatedAt:   time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC),
	}
}

func TestPersonalNotificationContainsMessageAndProfile(t *testing.T) {
	item := notificationFixture(t, SubmitInput{
		Company:         "小明",
		Industry:        "个人联系",
		Contact:         "wx: xiaoming",
		OpenA:           "想做一个个人知识库",
		OpenB:           "page=contact-personal;t=1",
		ProfileCompany:  "个人工作室",
		ProfileRole:     "独立开发者",
		ProfileIndustry: "软件",
	})
	subject, body := formNotification(item)
	if !strings.HasPrefix(subject, "[联系表单] 个人 · 小明") {
		t.Errorf("subject = %q", subject)
	}
	for _, want := range []string{
		"新的个人联系提交", "留言：", "想做一个个人知识库",
		"画像公司：个人工作室", "画像职务：独立开发者", "画像行业：软件",
		"联系方式：wx: xiaoming", "页面来源：联系页 · 个人版",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
}

func TestEnterpriseNotificationContainsDiagnosis(t *testing.T) {
	item := notificationFixture(t, SubmitInput{
		Company:     "ACME 制造",
		Industry:    "制造业",
		Contact:     "13800000000",
		Scale:       "200 人",
		Topics:      []string{"AI 客服", "数据分析"},
		OpenA:       "客服响应慢，工单堆积。",
		OpenB:       "page=contact-v3;qs=12",
		ContactName: "张三",
	})
	subject, body := formNotification(item)
	if !strings.HasPrefix(subject, "[联系表单] 企业 · ACME 制造") {
		t.Errorf("subject = %q", subject)
	}
	for _, want := range []string{
		"新的企业联系提交", "诊断摘要：", "客服响应慢，工单堆积。",
		"关注话题：AI 客服 / 数据分析", "规模：200 人", "联系人：张三",
		"页面来源：联系页 v3 · 12 问",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "画像公司：—") {
		t.Errorf("empty profile should render a dash:\n%s", body)
	}
}

func TestFormNotificationSubjectIsBounded(t *testing.T) {
	item := Submission{
		ID:        "1",
		Company:   strings.Repeat("长", 500),
		Payload:   []byte(`{"openA":"x"}`),
		Status:    StatusNew,
		CreatedAt: time.Unix(0, 0),
	}
	subject, _ := formNotification(item)
	if n := len([]rune(subject)); n > 900 {
		t.Errorf("subject runes = %d, want <= 900", n)
	}
}

func TestFormBackoffLadder(t *testing.T) {
	cases := []struct {
		attempts int
		wantMin  time.Duration
	}{
		{1, time.Minute},
		{2, 5 * time.Minute},
		{3, 15 * time.Minute},
		{4, time.Hour},
		{5, time.Hour},
	}
	for _, tc := range cases {
		if got := formBackoff(tc.attempts); got != tc.wantMin {
			t.Errorf("formBackoff(%d) = %s, want %s", tc.attempts, got, tc.wantMin)
		}
	}
}

func TestFormNotificationHTMLContainsSolidGlassFrame(t *testing.T) {
	item := notificationFixture(t, SubmitInput{
		Company:         "小明",
		Industry:        "个人联系",
		Contact:         "wx: xiaoming",
		OpenA:           "想做一个个人知识库\n第二行",
		OpenB:           "page=contact-personal;t=1",
		ProfileCompany:  "个人工作室",
		ProfileRole:     "独立开发者",
		ProfileIndustry: "软件",
	})
	htmlBody := formNotificationHTML(item)
	for _, want := range []string{
		"<!doctype html>", "FDE2E™ Hive", "个人", "未处理", "小明",
		"留言", "想做一个个人知识库", "画像", "公司 · 个人工作室",
		"wx: xiaoming", "<table", "background-color:#e4e6eb",
	} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("html body missing %q", want)
		}
	}
	if strings.Contains(htmlBody, "<style") || strings.Contains(htmlBody, "backdrop-filter") || strings.Contains(htmlBody, "var(--") {
		t.Errorf("mail HTML must be inline-style and client-safe (no <style>/backdrop-filter/vars)")
	}
}

func TestEnterpriseNotificationHTMLContainsStructure(t *testing.T) {
	item := notificationFixture(t, SubmitInput{
		Company:  "ACME 制造",
		Industry: "制造业",
		Contact:  "13800000000",
		Scale:    "200 人",
		Topics:   []string{"AI 客服"},
		OpenA:    "客服响应慢，工单堆积。",
		OpenB:    "page=contact-v3;qs=12",
	})
	htmlBody := formNotificationHTML(item)
	for _, want := range []string{"企业", "诊断摘要", "客服响应慢，工单堆积。", "关注话题", "200 人"} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("enterprise html missing %q", want)
		}
	}
}
