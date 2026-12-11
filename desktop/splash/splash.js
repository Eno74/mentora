// The window shows this page until the backend is ready. When it cannot start, or stops, the app
// comes back here with ?error=<reason>.
const reasons = {
  start: 'Mentora를 시작하지 못했습니다.',
  stopped: 'Mentora의 내부 서버가 멈췄습니다.',
};
const reason = new URLSearchParams(window.location.search).get('error');
if (reason) {
  const status = document.getElementById('status');
  status.className = 'error';
  status.textContent = `${reasons[reason] ?? reasons.start} 앱을 닫았다가 다시 실행해 주세요. 계속되면 %APPDATA%\\Mentora\\logs\\mentora.log 파일을 확인하세요.`;
}
