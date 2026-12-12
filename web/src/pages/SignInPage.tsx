import { type FormEvent, useState } from 'react';
import { api } from '../lib/api.ts';
import { loginResultText, problemText } from '../lib/messages.ts';
import type { Config } from '../lib/model.ts';
import { LogoMark } from '../lib/shell.tsx';

export function SignInPage({ config, onSignedIn }: { config: Config; onSignedIn: () => Promise<void> }) {
  // The server sends the browser back with ?login=<result> after Google.
  const [notice] = useState(() => loginResultText(new URLSearchParams(window.location.search).get('login')));
  const [email, setEmail] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const devLogin = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api.devLogin(email);
      await onSignedIn();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="page signin">
      <h1 className="brand signin-brand">
        <LogoMark />
        Mentora
      </h1>
      <p className="muted">강의 자료를 올리면 학습 노트로 정리합니다. 요약에는 각자 자기 LLM API 키를 씁니다.</p>
      {notice && <p className="error">{notice}</p>}
      {config.google_login ? (
        <a className="button button-primary" href="/api/auth/login">
          Google 계정으로 로그인
        </a>
      ) : (
        <p className="muted">이 서버에는 Google 로그인이 설정되어 있지 않습니다.</p>
      )}
      {config.dev_login && (
        <form className="card" onSubmit={devLogin}>
          <h2>테스트 로그인</h2>
          <p className="muted">개발 빌드에만 있는 로그인입니다. 허용 목록에 있는 주소로 Google 없이 들어갑니다.</p>
          <label className="field">
            <span>이메일</span>
            <input
              type="email"
              name="email"
              required
              autoComplete="off"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </label>
          {error && <p className="error">{error}</p>}
          <button type="submit" className="button" disabled={busy}>
            테스트 로그인
          </button>
        </form>
      )}
    </main>
  );
}
