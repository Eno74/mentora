[한국어](README.md) · [English](README.en.md) · [简体中文](README.zh.md) · [日本語](README.ja.md)

# Mentora

学习用的网页应用。上传课件后会生成整理笔记，也可以对着原文向 AI 提问。

<p align="center">
  <a href="docs/images/study.webp"><img src="docs/images/study.webp" width="600" alt="左边是课件，中间是整理笔记，选中课件里的一句话后向右边的 AI 提问"></a>
</p>

支持 PDF、韩文 HWP 和 PowerPoint 文件。笔记按原文页码分段，翻动一边，另一边会跟着走。选中课件里的句子提问，回答会附上依据的页码，点一下就能跳过去。还可以上传往年试题来做题和批改，或者按考试日期安排复习计划。

只有获准的 Google 账号才能登录，AI 使用各自填写的 API 密钥。图中的课件和回答都是编的。

## 运行

需要 Go 1.27.3 和 Node.js 22.12 或更高版本。

```sh
npm --prefix web ci
npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
```

用 Chrome 打开 localhost:8091，在测试登录（테스트 로그인）里填 `me@example.com`。再到设置（설정）的“LLM API 넣기”里选 `Fake (dev build)`，密钥填 `fake-key-for-local-test`，就能用假回答试用。界面只有韩文。

服务端用 Go 和 SQLite，界面用 React。功能细节见 [docs/features.md](docs/features.md)，结构见 [docs/architecture.md](docs/architecture.md)（文档为韩文）。[MIT](LICENSE)，代码字体为 [OFL](web/src/fonts)。
