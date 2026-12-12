package lms

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// The fragments below are cut from eclass.seoultech.ac.kr's pages as a
// signed-in student got them in December 2026 (study lms-probe), with the
// student number, names, e-mail addresses, keys and titles replaced.

// A lecture material's page asks for its attachments at
// /ilos/cls/st/co/efile_list.acl and puts them in #tbody_file; an
// assignment's page also asks for the student's own submission (named by a
// variable) and the feedback on it (put elsewhere), which are not read.
func TestILOSRealFileCalls(t *testing.T) {
	material := `<script>
$(function() {
  setSelectActivity("lecture_material", "1000001");
  $.ajax({
    url: "/ilos/cls/st/co/efile_list.acl",
    type: "POST",
    data: { 
      ud : "20260000",
      ky : "A2026310000011001",
      pf_st_flag : "2",
      CONTENT_SEQ : "AAAAAAAAAAAA1",
      encoding : "utf-8"
          },
    async: false,
    success: function(html){
            $("#tbody_file").append(html);
            if($("#tbody_file").find("a").length > 0){
              $("#tbody_file").show();
            }
      },
    error : ajaxErrorMsg
  });
  $(".editor_content").setEditorView();
});
function qnaListForm(){
  $.ajax({
    url: "/ilos/cls/st/qna/activity_qna_list_form.acl",
    type: "POST",
    data: { T_MENU_ID : "lecture_material", T_ARTL_NUM : "1000001", encoding : "utf-8" },
    success: function(data) { $("#qna_list_form").html(data); }
  });
}
</script>`
	calls := ilosFileCalls([]byte(material))
	want := url.Values{"ud": {"20260000"}, "ky": {"A2026310000011001"}, "pf_st_flag": {"2"}, "CONTENT_SEQ": {"AAAAAAAAAAAA1"}}
	if len(calls) != 1 || calls[0].path != "/ilos/cls/st/co/efile_list.acl" || calls[0].form.Encode() != want.Encode() {
		t.Errorf("calls of a lecture material = %+v", calls)
	}

	report := `<script>
$.ajax({ url: "/ilos/cls/st/co/efile_list.acl", type: "POST",
  data: { ud : "20260000", ky : "A2026310000011001", pf_st_flag : "2", CONTENT_SEQ : "BBBBBBBBBBBB2", encoding : "utf-8" },
  success: function(html){ $("#tbody_file").append(html); } });
var content_seq = "CCCCCCCCCCCC3";
$.ajax({ url: "/ilos/cls/st/co/efile_list.acl", type: "POST",
  data: { ud : "20260000", ky : "A2026310000011001", pf_st_flag : "2", CONTENT_SEQ : content_seq, TURNITIN_SEQ : "", encoding : "utf-8" },
  success: function(html){ $("#tbody_submit_file").append(html); } });
$.ajax({ url: "/ilos/cls/st/co/efile_list.acl", type: "POST",
  data: { ud : "20260000", ky : "A2026310000011001", pf_st_flag : "2", CONTENT_SEQ : "DDDDDDDDDDDD4", encoding : "utf-8" },
  async: false,
  success: function(html){ $("#feedback_file_list_1000002").append(html); } });
</script>`
	calls = ilosFileCalls([]byte(report))
	if len(calls) != 1 || calls[0].form.Get("CONTENT_SEQ") != "BBBBBBBBBBBB2" {
		t.Errorf("calls of an assignment = %+v (only the assignment's own files)", calls)
	}
}

// The attachment list: a.file_down with the name, a preview, and an AI
// summary in an li of its own, which is not a file.
func TestILOSRealAttachments(t *testing.T) {
	body := `<script>$(function(){ $(".supporters_summary").setMarkedText(); });</script>
    <div class="attach_title font_subtitle2">첨부파일</div>
    <ul class="attach_list">
    <li>
      <div class="file_icon icon_PDF"></div>
      <div class="file_info_wrap"><div class="file_info">
          <div class="file_title">
            <a class="font_subtitle3 file_down" href="/ilos/co/efile_download.acl?FILE_SEQ=FFFFFFFFFFFF1&amp;CONTENT_SEQ=1000001&amp;ky=A2026310000011001&amp;ud=20260000&amp;pf_st_flag=2" target='file_down' title="첨부파일 다운로드">1강 강의자료 .pdf</a>
            <span class="font_caption1 file_size">167.2KB</span>
          </div>
          <div class="attach_button_wrap">
            <a class="font_subtitle3 icon_preview attach_button_icon" href="/ilos/co/efile_preview_check_form.acl?FPP=UkVEQUNURUQ" title="문서미리보기" target="_blank"><span class="hidden_txt">문서미리보기</span></a>
          </div>
      </div></div>
    </li>
      <li id="file_summary_FFFFFFFFFFFF1" class="supporters_summary_container">
        <div class="supporters_summary_wrap"><div class="supporters_summary font_body1">### 요약</div></div>
      </li>
    </ul>`
	base, _ := url.Parse("https://eclass.example.ac.kr/ilos/cls/st/co/efile_list.acl")
	files, err := ilosAttachments(&Page{URL: base, Body: []byte(body)}, "lecture_material:1000001")
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	f := files[0]
	if f.Name != "1강 강의자료 .pdf" || !strings.HasPrefix(f.URL, "https://eclass.example.ac.kr/ilos/co/efile_download.acl?FILE_SEQ=FFFFFFFFFFFF1") {
		t.Errorf("file = %+v", f)
	}
	if strings.Contains(f.ID, "20260000") {
		t.Errorf("the file's id %q holds the student number", f.ID)
	}
}

// The deadline list: a.todo_wrap with goLecture('KJKEY', 'CATEGORY', 'SEQ')
// in its href and dates without a year; videos are left out.
func TestILOSRealTodos(t *testing.T) {
	body := `<style>.todo_list .todo_wrap{ display: none; }</style>
    <a class="todo_wrap on" href="javascript:goLecture('A2026310000011001','lecture_weeks','1000003')"  data-id="lecture_weeks" data-kj="A2026310000011001">
      <input type="hidden"  id ="todo_list_kj_0" value="A2026310000011001"/>
      <input type="hidden"  id ="todo_list_gubun_0" value="lecture_weeks"/>
      <div class="todo_title font_subtitle3"><span>[영상]</span> 8주 강의 </div>
      <div class="todo_sub_wrap">
        <div class="todo_subjt font_body2">자료구조(001-01)</div>
        <div class="todo_date font_caption3"><span class="todo_d_day font_subtitle5">D-6</span>
          <span class="todo_date">시작됨 ~ 12월 18일 (금) 23:59</span></div>
      </div>
    </a>
    <a class="todo_wrap on" href="javascript:goLecture('A2026310000011001','report','1000004')"  data-id="report" data-kj="A2026310000011001">
      <input type="hidden"  id ="todo_list_kj_1" value="A2026310000011001"/>
      <input type="hidden"  id ="todo_list_gubun_1" value="report"/>
      <div class="todo_title font_subtitle3"><span>[과제]</span> 기말 보고서 </div>
      <div class="todo_sub_wrap">
        <div class="todo_subjt font_body2">자료구조(001-01)</div>
        <div class="todo_date font_caption3"><span class="todo_d_day font_subtitle5">D-6</span>
          <span class="todo_date">12월 18일 (금) 23:59</span></div>
      </div>
    </a>
    <a class="todo_wrap on" href="javascript:goLecture('A2026310000011001','survey','1')"  data-id="survey" data-kj="A2026310000011001">
      <div class="todo_title font_subtitle3"><span>[설문]</span> 강의 만족도 조사 </div>
      <div class="todo_sub_wrap"><div class="todo_subjt font_body2">자료구조(001-01)</div>
        <div class="todo_date font_caption3"><span class="todo_d_day">D-24</span><span class="todo_date">1월 5일 (화) 23:59</span></div></div>
    </a>`
	now := time.Date(2026, 12, 12, 17, 0, 0, 0, Seoul)
	todos, err := ilosTodos([]byte(body), now)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, td := range todos {
		got = append(got, td.kj+" "+td.id+" "+td.kind+" "+td.title+" "+td.due.Format("2006-01-02 15:04"))
	}
	if !slices.Equal(got, []string{
		"A2026310000011001 report:1000004 assignment 기말 보고서 2026-12-18 23:59",
		"A2026310000011001 survey:1 other 강의 만족도 조사 2027-01-05 23:59",
	}) {
		t.Errorf("todos = %q", got)
	}
}

// A date without a year is the one nearest now; "만료됨" (over) is none.
func TestDueOf(t *testing.T) {
	now := time.Date(2026, 12, 12, 17, 0, 0, 0, Seoul)
	cases := []struct{ in, want string }{
		{"12월 31일 (목) 23:59", "2026-12-31 23:59"},
		{"1월 5일 (화) 23:59", "2027-01-05 23:59"},
		{"11월 30일 오후 1:30", "2026-11-30 13:30"},
		{"2026.10.07 (수) 23:59", "2026-10-07 23:59"},
		{"만료됨", ""},
	}
	for _, c := range cases {
		got := ""
		if d, ok := dueOf(c.in, now); ok {
			got = d.Format("2006-01-02 15:04")
		}
		if got != c.want {
			t.Errorf("dueOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestILOSState(t *testing.T) {
	for in, want := range map[string]string{
		"2026.03.09 ~ 2026.03.16 23:59 미 제출": StateMissing,
		"제출 완료 2026.03.16":                   StateSubmitted,
		"응시완료":                               StateSubmitted,
		"미응시":                                StateMissing,
		"2026.03.09 ~ 2026.03.16 23:59":      "",
	} {
		if got := ilosState(in); got != want {
			t.Errorf("ilosState(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFirstTime(t *testing.T) {
	now := time.Date(2026, 9, 20, 9, 0, 0, 0, Seoul)
	cases := []struct{ in, want string }{
		{"시험 일시: 10월 23일(목) 오후 3시, 장소 미래관", "2026-10-23 15:00"},
		{"2026년 10월 23일 (목) 10:30 ~ 12:00 시험, 11월 1일 재시험", "2026-10-23 10:30"},
		{"재시험 11월 1일, 본시험 2026.10.23", "2026-11-01 00:00"},
		{"1월 5일 기말 리포트", "2027-01-05 00:00"},
		{"날짜 미정", ""},
	}
	for _, c := range cases {
		got := ""
		if d, ok := FirstTime(c.in, now); ok {
			got = d.Format("2006-01-02 15:04")
		}
		if got != c.want {
			t.Errorf("FirstTime(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The syllabus: the classroom's script names the pop-up's form, which the
// plan is asked with; the plan's text is its rows.
func TestILOSRealSyllabus(t *testing.T) {
	room := `<script>
function lecPlanViewPop(){
  $("#plan_view_pop").dialog("open");
  if($("#plan_view_pop").html() == ""){
    circleLoaderAppend4("plan_view_pop");
    $.ajax({
      url: "/ilos/main/rg/regular_view_pop.acl",
      type: "POST",
      data: {
        KJKEY : "A2026310000011001",
        ORG_SECT : "A",
        YEAR : "2026",
        TERM : "3",
        LEDG_YEAR : "2026",
        LEDG_SESSN : "3",        
        LSSN_CD : "100001",
        SUBJT_NO : "11001",
        encoding : "utf-8"
      },
      async: true,
      success: function(data){ $("#plan_view_pop").html(data); },
      error : ajaxErrorMsg
    });
  }
}
</script>`
	var form url.Values
	for _, c := range ilosCalls([]byte(room)) {
		if c.path == ilosPlanPop {
			form = c.form
		}
	}
	if form.Get("KJKEY") != "A2026310000011001" || form.Get("LSSN_CD") != "100001" || form.Has("encoding") {
		t.Errorf("syllabus form = %v", form)
	}

	plan := `<table class="bbsview"><caption>강의계획서 상세보기</caption><tbody>
<tr><th>교과목명</th><td>자료구조&nbsp;</td></tr>
<tr><th>성적평가방법</th><td>중간 30%, 기말 30%, 과제 20%, 출석 20%&nbsp;</td></tr>
</tbody></table>
<table class="bbsview"><caption>강의계획서 상세보기</caption><tbody>
<tr><th>주</th><th>내용</th><th>비고</th></tr>
<tr><td>8</td><td>중간고사</td><td>필기고사</td></tr>
</tbody></table>`
	text, err := ilosPlanText([]byte(plan))
	if err != nil || text != "교과목명\n자료구조\n성적평가방법\n중간 30%, 기말 30%, 과제 20%, 출석 20%\n주\n내용\n비고\n8\n중간고사\n필기고사" {
		t.Errorf("plan text = %q, %v", text, err)
	}
}
