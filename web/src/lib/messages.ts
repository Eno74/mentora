// The words the page shows for the server's reason codes and for job states.
import { ApiError } from './api.ts';
import { documentType, type Job, type JobStatus, type Material } from './model.ts';

const problems: Record<string, string> = {
  network: '서버에 연결하지 못했습니다. 잠시 뒤 다시 시도하세요.',
  login_required: '로그인이 필요합니다.',
  not_allowed: '이 계정은 아직 사용할 수 없습니다. 허용 목록에 없는 주소입니다.',
  not_found: '찾을 수 없습니다. 이미 지워졌을 수 있습니다.',
  rate_limited: '요청이 너무 많습니다. 잠시 뒤 다시 시도하세요.',
  invalid_past_exam: '기출 정보가 맞지 않습니다. 이름·연도·학기·종류를 확인하세요.',
  past_exam_mixed: '기출 세트 하나는 문서 하나, 글 하나, 또는 쪽을 찍은 그림 여러 장입니다. 문서는 따로 올려 주세요.',
  past_exam_too_long: '기출 하나로 올리기에는 너무 깁니다. 나눠서 올려 주세요.',
  past_exam_busy: '이 기출의 문제를 이미 추출하는 중이거나 추출 차례를 기다리는 중입니다.',
  too_many_pictures: '사진은 시험 하나에 20장까지입니다. 한 장씩 나누거나 몇 장을 빼 주세요.',
  invalid_question: '문항 내용이 맞지 않습니다. 문제 글과 유형, 영역을 확인하세요.',
  no_questions: '조건에 맞는 문항이 없습니다.',
  grader_needed: '이 문항은 AI가 채점합니다. 설정에서 API 키를 저장하세요.',
  answer_too_long: '답이 너무 깁니다.',
  appeal_too_long: '이의 내용이 너무 깁니다. 2,000자 안으로 줄이세요.',
  appeal_running: '이 답의 이의 제기를 이미 보고 있습니다. 답이 나온 뒤 다시 하세요.',
  appeal_self_marked: '직접 채점한 답은 이의 제기를 할 수 없습니다.',
  appeal_empty_answer: '빈 답은 이의 제기를 할 수 없습니다.',
  too_many_appeals: '한 답에 이의 제기는 10번까지 할 수 있습니다.',
  limit_reached: '만들 수 있는 개수를 다 썼습니다. 안 쓰는 것을 지운 뒤 다시 시도하세요.',
  storage_full: '계정에 올릴 수 있는 용량을 다 썼습니다. 안 쓰는 자료를 지운 뒤 다시 시도하세요.',
  invalid_name: '이름을 입력하세요.',
  invalid_key: 'API 키 형식이 아닙니다. 키 전체를 그대로 붙여 넣었는지 확인하세요.',
  invalid_model: '모델 ID에 쓸 수 없는 글자가 있습니다.',
  unknown_provider: '지원하지 않는 제공자입니다.',
  key_missing: '이 제공자의 API 키가 없습니다. 설정에서 키를 먼저 저장하세요.',
  key_rejected:
    '서비스가 이 키를 받아들이지 않았습니다. 키를 끝까지 복사했는지, 지워지거나 만료된 키가 아닌지 확인하세요.',
  key_billing: '이 키의 계정에 잔액이나 사용 한도가 남아 있지 않습니다. 서비스에서 결제 상태를 확인하세요.',
  provider_busy: '서비스의 사용량 제한에 걸렸습니다. 잠시 뒤 다시 시도하세요.',
  models_unreachable: '서비스에 연결하지 못했습니다. 주소가 맞는지 확인하거나 잠시 뒤 다시 시도하세요.',
  models_unavailable: '서비스에서 모델 목록을 받지 못했습니다. 모델 ID를 직접 입력하세요.',
  invalid_base_url: '주소는 https:// 로 시작하는 OpenAI 호환 API 주소여야 합니다(예: https://api.example.com/v1).',
  base_url_private:
    '공개 인터넷 주소가 아니어서 연결하지 않았습니다. 이 서버 안이나 내 PC·사설망의 주소는 쓸 수 없습니다.',
  too_large: '파일이 너무 큽니다.',
  unsupported_type:
    '올릴 수 없는 파일 형식입니다. 자료는 PDF·한글(.hwp, .hwpx)·PowerPoint(.pptx)와 텍스트(.txt, .md), 강의계획서는 PDF·한글·PowerPoint·텍스트와 그림(PNG, JPEG, WebP)을 받습니다.',
  syllabus_too_long: '강의계획서로 읽기에는 너무 깁니다. 강의 자료라면 자료로 올리세요.',
  invalid_syllabus: '입력한 값 중 형식이 맞지 않는 것이 있습니다. 날짜, 시각, 주 번호, 비율을 확인하세요.',
  invalid_timetable_link:
    '에브리타임 시간표 링크가 아닙니다. 에브리타임에서 시간표의 공유 링크(https://everytime.kr/@…)를 복사해 그대로 붙여 넣으세요.',
  timetable_not_found: '이 링크의 시간표를 찾을 수 없습니다. 링크를 끝까지 복사했는지 확인하세요.',
  timetable_private:
    '이 시간표는 친구에게만 공개되어 있어 가져올 수 없습니다. 에브리타임에서 시간표 공개 범위를 "전체 공개"로 바꾸거나 시간표 캡처를 올리세요.',
  timetable_unavailable: '에브리타임에서 시간표를 가져오지 못했습니다. 잠시 뒤 다시 시도하거나 시간표 캡처를 올리세요.',
  timetable_empty: '이 시간표에는 과목이 없습니다.',
  invalid_timetable: '가져올 과목을 하나 이상 고르고, 한 과목에 시간표 과목을 둘 이상 넣지 마세요.',
  invalid_time:
    '시간 설정을 확인하세요. 하루는 1시간 이상, 하루 공부는 30분에서 16시간 사이이고, 막힌 시간에는 요일을 하나 이상 골라야 합니다.',
  invalid_request: '요청 형식이 맞지 않습니다. 페이지를 새로 고친 뒤 다시 시도하세요.',
  no_text:
    '이 파일에서 텍스트를 꺼낼 수 없습니다. 스캔한 이미지로 된 PDF나 그림만 있는 한글 문서·슬라이드에는 텍스트가 없어 요약할 수 없습니다. 텍스트가 들어 있는 파일로 다시 올려 주세요.',
  unreadable: '파일을 읽을 수 없습니다. 손상됐거나 암호가 걸린 PDF일 수 있습니다.',
  too_many_pages: '문서 쪽수가 너무 많습니다. 나눠서 올려 주세요.',
  hwp_password: '암호가 걸린 한글 문서는 읽을 수 없습니다. 한글에서 암호를 풀고 저장한 뒤 다시 올려 주세요.',
  hwp_distribution:
    '배포용(읽기 전용) 한글 문서라 글을 가져올 수 없습니다. 편집할 수 있는 원본 파일을 받아 올려 주세요.',
  hwp_old: '한글 97(HWP 3.0) 형식의 문서입니다. 한글에서 .hwp나 .hwpx로 다시 저장해 올려 주세요.',
  office_password: '암호가 걸린 파일은 읽을 수 없습니다. 암호를 풀고 저장한 뒤 다시 올려 주세요.',
  ppt_old: 'PowerPoint 97-2003(.ppt) 형식의 파일입니다. PowerPoint에서 .pptx나 PDF로 다시 저장해 올려 주세요.',
  too_much_text: '파일의 글자 수가 너무 많습니다. 나눠서 올려 주세요.',
  not_utf8: '텍스트 파일이 UTF-8이 아닙니다. UTF-8로 저장한 뒤 다시 올려 주세요.',
  upload_failed: '파일이 끝까지 올라오지 않았습니다. 다시 시도하세요.',
  invalid_materials: '요약할 자료를 하나 이상 고르세요.',
  job_too_large: '고른 자료가 한 번에 처리하기에는 너무 깁니다. 자료를 줄여서 다시 시도하세요.',
  too_many_jobs: '아직 끝나지 않은 작업이 많습니다. 하나가 끝난 뒤 다시 시도하세요.',
  cross_origin: '요청이 거부됐습니다. 페이지를 새로 고친 뒤 다시 시도하세요.',
  csrf: '요청이 거부됐습니다. 페이지를 새로 고친 뒤 다시 시도하세요.',
  drive_unavailable: '이 앱 빌드에는 Google 드라이브 연결이 설정되어 있지 않습니다.',
  drive_not_connected: 'Google 드라이브를 먼저 연결하세요.',
  drive_busy: '동기화가 이미 진행 중입니다. 끝난 뒤 다시 시도하세요.',
  drive_connected: 'Google 드라이브가 이미 연결되어 있습니다. 다른 계정을 쓰려면 먼저 연결을 끊으세요.',
  jobs_active: '진행 중인 요약 작업이 있습니다. 작업이 끝난 뒤 동기화하세요.',
  not_pdf: '강의 노트와 수업 녹취는 PDF·한글·PPTX 자료에만 붙일 수 있습니다.',
  transcript_empty: '이 파일에서 녹취 글을 읽지 못했습니다. txt, srt, vtt 파일인지 확인하세요.',
  transcript_too_long: '녹취가 너무 깁니다. 수업 하나씩 나눠서 올려 주세요.',
  invalid_transcript_materials: '짝지을 PDF 강의자료를 하나 이상, 같은 자료는 한 번씩만 고르세요.',
  transcript_too_many_pages: '고른 강의자료의 쪽수를 모두 더하면 너무 많습니다. 자료를 줄여서 다시 올려 주세요.',
  transcript_busy: '이 녹취는 이미 다 정리됐거나 지금 정리하는 중입니다.',
  empty_memory: '메모리 내용을 쓰세요.',
  memory_too_long: '메모리가 너무 깁니다. 한 문장, 500자 안으로 줄여 주세요.',
  invalid_memory: '메모리 종류를 고르세요.',
  note_busy: '이 노트는 이미 끝났거나 지금 만드는 중입니다.',
  cli_missing: '이 PC에서 CLI를 찾지 못했습니다. 설치한 뒤 다시 확인하세요.',
  key_unreadable: '저장된 API 키를 읽을 수 없습니다. 설정에서 키를 다시 저장하세요.',
  cli_off: '이 CLI는 Mentora에서 꺼져 있습니다. 설정의 로컬 AI CLI에서 켠 뒤 다시 보내세요.',
  chat_busy: '이 대화의 답을 아직 쓰는 중입니다. 끝나거나 중지한 뒤 보내세요.',
  no_vision: '고른 모델은 그림을 읽지 못해 잘라낸 영역을 보낼 수 없습니다. 그림을 빼거나 그림을 읽는 모델을 고르세요.',
  invalid_page: '자료에 없는 쪽입니다.',
  invalid_attachment: '첨부를 보낼 수 없습니다. 다시 선택해 주세요.',
  question_too_long: '질문이 너무 깁니다. 8,000자 안으로 줄여 주세요.',
  too_many_attachments: '첨부는 질문 하나에 4개까지입니다.',
  empty_question: '질문을 쓰세요.',
  not_an_answer: '갈래는 답변에서만 만들 수 있습니다.',
  nothing_to_answer: '마지막 질문에는 이미 답이 있습니다.',
  lms_invalid_url: 'LMS 주소는 https:// 로 시작하는 학교 사이트 주소여야 합니다.',
  lms_invalid_token: 'Canvas 액세스 토큰을 공백 없이 그대로 붙여 넣으세요.',
  lms_account_missing: '학교 아이디와 비밀번호를 입력하세요.',
  lms_bad_login: '학교 LMS가 아이디나 비밀번호를 받아들이지 않았습니다. 학교 사이트에서 직접 로그인되는지 확인하세요.',
  lms_verify_required:
    '학교 LMS가 인증 코드 같은 추가 인증을 요구합니다. Mentora는 아직 이 단계를 지원하지 않습니다. 학교 사이트에서 추가 인증을 끌 수 있는지 확인하세요.',
  lms_no_login_form:
    '학교 사이트에서 로그인 양식을 찾지 못했습니다. 학교가 다른 사이트(통합 로그인)로 로그인한다면 아직 연결할 수 없습니다.',
  lms_too_many_logins: '로그인을 너무 여러 번 시도했습니다. 15분쯤 뒤에 다시 하세요.',
  lms_unavailable: '이 서버에서는 학교 LMS 연결을 쓸 수 없습니다.',
  lms_connected: '이미 연결된 LMS가 있습니다. 다른 학교를 연결하려면 먼저 연결을 해제하세요.',
  lms_not_connected: '학교 LMS를 먼저 연결하세요.',
  lms_signed_out: '학교 LMS 로그인이 끝났습니다. 다시 로그인하세요.',
  lms_no_recipe: '이 LMS는 아직 읽는 방법을 모릅니다. AI로 읽는 방법을 먼저 배우세요.',
  lms_busy_here: '학교 LMS에서 다른 작업을 하는 중입니다. 끝난 뒤 다시 시도하세요.',
  lms_not_synced: '이 과목을 먼저 동기화하세요. 아직 Mentora 과목과 이어지지 않았습니다.',
  lms_invalid_schedule: '동기화 일정은 매일 또는 요일 하나와 00:00~23:59 사이 시각으로 정하세요.',
  audio_not_supported: '녹음 파일은 아직 글로 바꾸지 못합니다. 녹음은 글로 바꾼 파일(txt·srt·vtt)로 올려 주세요.',
  office_file: 'PPT·워드·엑셀 파일은 PDF로 저장해서 올려 주세요.',
  duplicate: '이미 올린 파일입니다. 건너뜁니다.',
  too_many_files: '한 번에 올릴 수 있는 개수를 넘었습니다. 나눠서 올려 주세요.',
  invalid_choice: '이 파일에는 고를 수 없는 값입니다.',
  course_needed: '과목을 먼저 고르세요.',
  pair_needed: '녹취와 같이 볼 강의 자료(PDF·한글·PPTX)를 고르세요.',
  nothing_to_sort: 'AI에게 물을 파일이 없습니다. 모두 과목과 주차가 정해졌습니다.',
  sort_busy: '이미 AI가 정리하는 중입니다.',
};

const lmsProblems: Record<string, string> = {
  lms_signed_out: '학교 LMS 로그인이 끝났습니다. 다시 로그인하세요.',
  lms_changed:
    '학교 LMS 화면이 예상과 달라 읽지 못했습니다. LMS가 바뀌었을 수 있습니다. 아래에서 AI로 읽는 방법을 새로 배울 수 있습니다.',
  lms_blocked: '읽기 전용 규칙에 걸려 요청을 보내지 않았습니다.',
  lms_wrong_course:
    '학교 LMS가 고른 과목 대신 다른 과목의 강의실을 보여 줘서 그 과목은 읽지 않았습니다. 다음 동기화에 다시 시도합니다.',
  lms_no_recipe: 'AI가 정해진 횟수 안에 이 LMS를 읽는 방법을 찾지 못했습니다. 다시 시도하면 읽은 데까지 이어서 합니다.',
  lms_busy: '학교 서버가 바빠 요청을 받지 않았습니다. 나중에 다시 동기화하세요.',
  lms_unreachable: '학교 LMS에 연결하지 못했습니다. 학교 서버가 멈췄거나 주소가 바뀌었을 수 있습니다.',
  lms_private_address: '학교 LMS 주소가 공개 인터넷 주소가 아니어서 연결하지 않았습니다.',
  storage_full: '저장 공간을 다 써서 자료를 더 가져오지 못했습니다.',
  limit_reached: '만들 수 있는 과목 수를 다 써서 과목을 만들지 못했습니다.',
};

/** What went wrong with the school LMS, from the code the app reports. */
export function lmsProblemText(code: string | undefined): string {
  if (!code) return '';
  return (
    lmsProblems[code] ??
    failures[code] ??
    (code.startsWith('lms_status_') ? '학교 LMS가 오류로 답했습니다.' : '학교 LMS를 읽지 못했습니다.')
  );
}

const lmsReasons: Record<string, string> = {
  view_only: '열람 전용',
  unsupported: 'PDF·한글·PPTX·텍스트가 아님',
  office_file: '워드·엑셀 파일',
  hwp_password: '암호 걸린 한글 문서',
  hwp_distribution: '배포용 한글 문서',
  hwp_old: '옛 한글(HWP 3) 문서',
  office_password: '암호 걸린 파일',
  ppt_old: '옛 PowerPoint(.ppt) 파일',
  too_large: '파일이 너무 큼',
  not_downloadable: '내려받기 막힘',
  no_text: '텍스트 없음',
  unreadable: '읽을 수 없는 파일',
  too_many_pages: '쪽수가 너무 많음',
  too_much_text: '글자가 너무 많음',
  not_utf8: 'UTF-8이 아님',
  unsupported_type: 'PDF·한글·PPTX·텍스트가 아님',
};

const pdfReasons: Record<string, string> = {
  unavailable: '변환기가 응답하지 않았습니다',
  timeout: '변환이 너무 오래 걸렸습니다',
  failed: '변환기가 이 문서를 그리지 못했습니다',
  pages: '변환한 PDF의 쪽과 글의 쪽이 맞지 않았습니다',
  too_many_pages: '변환한 PDF의 쪽수가 너무 많습니다',
  storage_full: '저장 공간이 부족합니다',
  pages_used: '이미 이 쪽 나눔으로 만든 노트·녹취가 있어 쪽을 바꾸지 않았습니다',
};

/** Why an HWP document or a presentation is not shown as its PDF, in a sentence. */
export function pdfReasonText(reason: string | undefined): string {
  return (reason && (pdfReasons[reason] ?? problems[reason])) || '변환하지 못했습니다';
}

/** Why a file of the LMS stayed a link, in a few words. */
export function lmsReasonText(reason: string | undefined): string {
  return (reason && lmsReasons[reason]) || '가져오지 못함';
}

const driveProblems: Record<string, string> = {
  drive_denied: 'Google 드라이브 연결을 취소했습니다.',
  drive_scope: '드라이브 접근을 허용하지 않아 연결하지 못했습니다. 다시 연결하고 드라이브 항목에 체크하세요.',
  drive_timeout: '브라우저에서 연결을 마치지 않아 시간이 지났습니다. 다시 연결하세요.',
  drive_login_failed: 'Google 드라이브를 연결하지 못했습니다. 다시 시도하세요.',
  drive_revoked: 'Google 계정에서 앱 연결이 해제됐습니다. 다시 연결하세요.',
  drive_changed: '동기화하는 동안 이 PC의 데이터가 바뀌었습니다. 다시 동기화하세요.',
  drive_full: 'Google 드라이브 저장 공간이 가득 찼습니다.',
  drive_failed: '동기화하지 못했습니다. 인터넷 연결을 확인하고 다시 시도하세요.',
  jobs_active: '진행 중인 요약 작업이 있습니다. 작업이 끝난 뒤 동기화하세요.',
};

/** What went wrong with the Drive copy, from the code the app reports. */
export function driveProblemText(code: string | undefined): string {
  if (!code) return '';
  return driveProblems[code] ?? '동기화하지 못했습니다.';
}

const driveOutcomes: Record<string, string> = {
  unchanged: '바뀐 것이 없었습니다.',
  uploaded: '이 PC의 데이터를 드라이브에 올렸습니다.',
  downloaded: '드라이브의 데이터를 이 PC로 받았습니다.',
  kept_local:
    '양쪽이 모두 바뀌어 더 늦게 바뀐 이 PC의 데이터를 남겼습니다. 드라이브에 있던 데이터는 Mentora/conflicts 폴더에 사본으로 두었습니다.',
  kept_remote:
    '양쪽이 모두 바뀌어 더 늦게 바뀐 드라이브의 데이터를 받았습니다. 이 PC에 있던 데이터는 드라이브의 Mentora/conflicts 폴더에 사본으로 두었습니다.',
};

/** What the last sync did, in words. */
export function driveOutcomeText(outcome: string | undefined): string {
  return (outcome && driveOutcomes[outcome]) || '';
}

/** What to tell the user when a request failed. */
export function problemText(error: unknown): string {
  if (error instanceof ApiError) {
    return problems[error.code] ?? `요청을 처리하지 못했습니다. (${error.status})`;
  }
  return '요청을 처리하지 못했습니다.';
}

const failures: Record<string, string> = {
  provider_auth: '제공자가 API 키를 거부했습니다. 키가 틀렸거나 폐기됐을 수 있습니다. 설정에서 키를 다시 저장하세요.',
  provider_permission: '이 API 키로는 선택한 모델을 쓸 수 없습니다.',
  provider_billing: '제공자 계정의 잔액이나 사용 한도가 남아 있지 않습니다.',
  provider_rate_limit: '제공자의 사용량 제한에 걸렸습니다. 잠시 뒤 다시 실행하세요.',
  provider_unavailable: '제공자 서버가 혼잡하거나 응답하지 않습니다. 잠시 뒤 다시 실행하세요.',
  provider_model_not_found: '제공자가 이 모델 ID를 모릅니다. 설정에서 모델 ID를 확인하세요.',
  provider_too_large: '요청이 모델이 받을 수 있는 크기를 넘었습니다.',
  provider_invalid_request: '제공자가 요청을 거부했습니다.',
  provider_network: '제공자 서버에 연결하지 못했습니다. 잠시 뒤 다시 실행하세요.',
  provider_timeout: '모델의 답이 한 번의 호출에 허용된 시간 안에 오지 않았습니다. 잠시 뒤 다시 실행하세요.',
  provider_protocol: '제공자의 응답을 읽을 수 없습니다.',
  step_limit: '모델이 정해진 단계 안에 노트를 완성하지 못했습니다. 다시 실행해 보세요.',
  token_limit: '작업 하나가 쓸 수 있는 토큰 한도에 닿아 멈췄습니다.',
  output_limit: '모델의 답이 한 번에 쓸 수 있는 길이를 넘어 잘렸습니다.',
  refused: '모델이 이 내용의 처리를 거절했습니다.',
  context_overflow: '자료가 모델이 한 번에 읽을 수 있는 길이를 넘습니다.',
  canceled: '취소한 작업입니다.',
  timeout: '작업이 너무 오래 걸려 중단됐습니다. 다시 실행해 보세요.',
  interrupted: '서버가 다시 시작되는 동안 작업이 끊겼습니다. 다시 실행하세요.',
  key_missing: 'API 키가 없습니다. 설정에서 키를 저장한 뒤 다시 실행하세요.',
  key_unreadable: '저장된 API 키를 읽을 수 없습니다. 설정에서 키를 다시 저장하세요.',
  material_missing: '고른 자료가 작업이 시작되기 전에 지워졌습니다.',
  course_missing: '과목이 지워졌습니다.',
  import_missing: '올린 파일이 지워졌습니다. 다시 올려 주세요.',
  past_exam_missing: '기출이 지워졌습니다.',
  no_vision: '고른 모델은 그림을 읽지 못합니다. 그림으로 된 기출은 그림을 읽는 모델로 추출하세요.',
  no_text: '기출에서 읽을 수 있는 내용을 찾지 못했습니다.',
  unreadable: 'PDF를 다시 읽지 못했습니다. 손상된 파일일 수 있습니다.',
  note_busy: '다른 작업이 이 노트를 이어받았습니다.',
  transcript_busy: '다른 작업이 이 녹취를 이어받았습니다.',
  too_many_jobs: '기다리는 작업이 많아 녹취 정리를 이어갈 작업을 만들지 못했습니다. 하나가 끝난 뒤 이어서 정리하세요.',
  cli_off: '이 CLI는 Mentora에서 꺼져 있습니다. 설정의 로컬 AI CLI에서 켠 뒤 다시 실행하세요.',
  cli_missing: '이 PC에서 CLI를 찾지 못했습니다. 설치했는지 확인하고, 설정의 로컬 AI CLI에서 다시 확인하세요.',
  cli_login:
    'CLI가 로그인되어 있지 않거나 로그인이 만료됐습니다. 설정의 로컬 AI CLI에서 로그인 창을 열어 다시 로그인한 뒤 실행하세요.',
  cli_limit: 'CLI에 로그인한 플랜의 사용량 한도에 닿았습니다. 한도가 풀린 뒤 다시 실행하세요.',
  cli_failed: 'CLI가 오류로 멈췄습니다. 다시 실행해 보고, 계속되면 CLI를 직접 실행해 상태를 확인하세요.',
  cli_no_result: 'CLI가 정해진 형식의 결과를 내지 못했습니다. 다시 실행해 보세요.',
};

/** Why a failed job failed, in words. */
export function failureText(job: Pick<Job, 'error'>): string {
  const code = job.error?.code ?? '';
  return failures[code] ?? '서버 안에서 오류가 났습니다. 다시 실행해 보세요.';
}

/**
 * What to tell the user when a model call made while they wait failed (marking a past exam answer): the provider's
 * failure in the words of a failed job, anything else as any refused request.
 */
export function modelProblemText(error: unknown): string {
  const failure = error instanceof ApiError ? failures[error.code] : undefined;
  if (failure !== undefined && error instanceof ApiError && problems[error.code] === undefined) return failure;
  return problemText(error);
}

const statuses: Record<JobStatus | 'ready' | 'waiting', string> = {
  ready: '시작 전',
  waiting: '차례 기다림',
  queued: '대기 중',
  running: '실행 중',
  done: '완료',
  failed: '실패',
};

export function statusText(status: JobStatus | 'ready' | 'waiting'): string {
  return statuses[status];
}

export function isActive(job: Job): boolean {
  return job.status === 'queued' || job.status === 'running';
}

const loginResults: Record<string, string> = {
  failed: '로그인하지 못했습니다. 다시 시도하세요.',
  denied: 'Google 로그인을 취소했습니다.',
  not_allowed: '이 Google 계정은 아직 사용할 수 없습니다. 허용 목록에 없는 주소입니다.',
};

/** The message for the ?login= value the server redirects back with, or '' when there is nothing to say. */
export function loginResultText(result: string | null): string {
  return (result !== null && loginResults[result]) || '';
}

/** One line about how much of a material could be read. */
export function materialSummary(material: Material): string {
  const chars = `${material.chars.toLocaleString('ko-KR')}자`;
  if (material.kind === 'text')
    return material.pages > 0 ? `${documentType(material)} · ${material.pages}쪽 · ${chars}` : `텍스트 · ${chars}`;
  const type = documentType(material);
  if (material.text_pages < material.pages) {
    return `${type} · ${material.pages}쪽 중 ${material.text_pages}쪽에만 텍스트 · ${chars}`;
  }
  return `${type} · ${material.pages}쪽 · ${chars}`;
}

/** A stored model ID as the provider pickers show it; a local CLI's "default" is its own choice. */
export function modelText(model: string): string {
  return model === 'default' ? 'CLI 기본 모델' : model;
}

export function dateTime(ms: number): string {
  if (!ms) return '';
  return new Date(ms).toLocaleString('ko-KR', { dateStyle: 'medium', timeStyle: 'short' });
}
