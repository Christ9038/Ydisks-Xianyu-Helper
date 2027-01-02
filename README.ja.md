# Ydisks Xianyu Helper

Go と React で構築された、闲鱼(Xianyu)のマルチアカウント管理・メッセージング・自動発送システムです。

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white)
[![リリース](https://github.com/Christ9038/Ydisks-Xianyu-Helper/actions/workflows/release.yml/badge.svg)](https://github.com/Christ9038/Ydisks-Xianyu-Helper/actions/workflows/release.yml)

<a href="https://trendshift.io/repositories/124130?utm_source=repository-badge&amp;utm_medium=badge&amp;utm_campaign=badge-repository-124130" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/repositories/124130" alt="Christ9038%2FYdisks-Xianyu-Helper | Trendshift" width="250" height="55"/></a>

[English README](README.md) · [中文 README](README.zh-CN.md) · 日本語ドキュメント · [English Wiki](docs/wiki/Home.md) ·
[中文 Wiki](docs/wiki/Home.zh-CN.md) · [コントリビューション](CONTRIBUTING.md) ·
[セキュリティポリシー](SECURITY.md) · [行動規範](CODE_OF_CONDUCT.md) · [ライセンス](#ライセンス)

標準の操作ガイドは [英語版 Wiki](docs/wiki/Home.md) です。主な利用者である中国語圏の Xianyu コミュニティ向けに、[中国語版 Wiki](docs/wiki/Home.zh-CN.md) も用意しています。初めての方は、手順を追って説明する [クイックスタートガイド](docs/wiki/Quick-Start-Guide.md) に従ってください。

> [!IMPORTANT]
> 本プロジェクトは、個人の技術学習および研究のみを目的としています。Xianyu および Alibaba から公式な許可は一切受けていません。
>
> 本プロジェクトは非公式のコミュニティツールであり、Xianyu、Alibaba Group、およびその関連会社との間に、提携・協力・許諾の関係はありません。
>
> 適用される法令、プラットフォームの規則、およびお使いのアカウントに認められた権限の範囲内でのみ使用してください。本コードの使用によって生じるすべての結果は利用者自身が単独で責任を負うものとし、作者は一切の責任を負いません。
>
> プラットフォームから本プロジェクトの公開停止を求められた場合、予告なく削除またはアーカイブされることがあります。
>
> アカウントのログイン中にプログラムを頻繁に再起動しないでください。再起動のたびに Xianyu へログイン認証情報を要求するため、要求が繰り返されるとリスク管理が作動する可能性があります。

## 概要

Ydisks Xianyu Helper は、Xianyu の出品者向けのセルフホスト型管理システムです。アカウントのランタイム、インスタントメッセージ、注文、商品、カード在庫、自動化ルール、AI 返信、異常通知を 1 つの Web コンソールに統合しています。複数の Xianyu アカウントを管理する、またはバーチャル商品を納品する個人や小規模チームでの利用を想定しています。

Go クライアントは、Xianyu のログイン、Cookie の更新、MTOP リクエスト、WebSocket のメッセージ経路を実装しています。QR ログイン、顔認証フロー、メッセージ接続、認証情報の更新、および大部分の業務ロジックは Go クライアントが処理します。Chromium は、ブラウザ環境を必要とする機能に使用します。

### Ydisks Referral Assistant との併用

クラウドドライブのリソース、チュートリアル、デジタルパッケージを通じて Xianyu の商品を宣伝している場合は、[Ydisks Referral Assistant](https://www.ydisks.com) を本プロジェクトと併用できます。商品、チャネル、プロモーション用アカウントごとに個別の短縮リンクを作成し、Ydisks コンソールで PV、UV、推移、ランキング、チャネル別・アカウント別のレポートを確認できます。

Ydisks はアクセスやコンバージョン見込み客の流入元を特定し、本プロジェクトはアカウントのメッセージ、注文、自動発送を処理します。リンクの作成とデータの確認方法は、[Ydisks Referral Assistant ガイド](https://docs.ydisks.com/guide/quick-start) を参照してください。

Ydisks の公式ツールである [Ydisks Drive Assistant](https://www.ydisks.com/drive-assistant)(全機能の利用にはサブスクリプションが必要)を使うと、Quark、Baidu、Xunlei の共有リンクを一括でバーチャル商品に変換し、本プロジェクトへアップロードできます。本プロジェクトは、このツールと連携するオープンソースのサードパーティコンポーネントです。[動画チュートリアル](https://www.bilibili.com/video/BV1EzUkz4EVT/)(中国語)と、[カード在庫](docs/wiki/Card-Inventory.md#use-with-ydisks-drive-assistant) の手順を参照してください。

### ユースケース

- 複数の Xianyu アカウントのオンライン状態とメッセージの一元管理
- デジタル商品、引き換えコード、リンク、画像の自動納品
- 支払い後の発送、段階的な値引き送料無料、レビュー特典、レビュー期限超過のリマインダー、未払い注文の価格変更
- 商品と注文の同期、リスト情報に基づく単一・複数バリエーションの判定と出品、および CSV/XLSX/TSV による一括出品(ZIP 画像は任意)
- OpenAI 互換エンドポイントを介した、制御可能な AI カスタマーサービス(エンドツーエンドの接続テスト付き)

### コミュニティ

![Ydisks Xianyu Helper の Telegram グループ](https://raw.githubusercontent.com/Christ9038/Ydisks-Xianyu-Helper/main/docs/img/telegram.jpg)

## 機能

| モジュール | 機能 |
| --- | --- |
| アカウント管理 | 複数アカウントの起動・停止、QR ログイン、プロフィールの更新、オンライン状態、ログイン監査、メモ。アカウントごとの IP プロキシ(HTTP/SOCKS5)に対応し、プロキシごとに 1 つのタブを表示、アカウントの移動、接続テスト、フェイルクローズ動作(ローカル IP には決してフォールバックしない)を備えます。 |
| 認証情報の更新 | Cookie/トークンの定期更新、WebSocket 認証情報の更新、復旧、クールダウン、失敗時の無効化。 |
| インスタントメッセージ | アカウントごとに分離されたチャット、履歴、Xianyu の絵文字、テキスト/画像、公式システムメッセージの認識、キーワード返信(複数の表現、部分一致または正規表現による照合、複数商品の適用範囲)、デフォルト返信、1 回限りの返信制限。商品別の初回返信では、選択した商品について購入者が初めて問い合わせたときに、設定済みのメッセージを 1 件(テキストと任意の画像)送信します。 |
| 自動化センター | 未払い注文の価格変更、支払い後の発送、エージェントまたは API による納品後の発送確認、複数仕様商品の仕様の自動入力、段階的な値引き送料無料、レビュー特典、レビューのリマインダー、失敗からの復旧、手動対応の通知、冪等性チェックポイント。 |
| アカウントタスク | ローカルに記録された購入者の受取確認イベントに基づく、イベント駆動の自動レビューと注文ごとに 1 回の「小红花」(赤い花)リクエスト、商品の毎日のリフレッシュ、手動実行、実行記録、冪等性の保護。 |
| カード在庫 | テキスト、バッチカード、画像、API による納品。一括インポート、一括での有効化/無効化/削除、数量と遅延の設定に加え、販売記録、手動での販売済みマーク、原価の修正に対応します。 |
| 商品管理 | 販売後の自動再出品(アカウントごとに任意で設定、Web で編集可能なカテゴリのみ、ショップアカウントは対象外)、商品ごとの在庫調整(単一・複数バリエーション、楽観的並行性制御)、同期、手動での関連付け、リストカードの `isSKU` に基づく単一・複数バリエーションの判定(欠落または `false` は単一バリエーションを意味する)、出品、画像の並べ替え、カテゴリ検索、一括出品。 |
| 納品テンプレート | 順序付きの複数メッセージによる納品と、注文・購入者・カード・カスタムの各変数。 |
| リソースライブラリ | 再利用可能な画像ライブラリと、複数のアカウントへ一度に出品できる商品テンプレート。テンプレートは Excel からインポートでき(1 回のインポートにつき最大 300 行)、一括出品シートでは行ごとの変数とともに共有の納品テンプレートを参照できます。 |
| 注文 | 同期、編集、未払い注文の価格変更、プラットフォームでの発送、カードの再送、例外処理。 |
| AI 返信 | OpenAI 互換または Anthropic の API、購入者の画像認識(任意、フルサービスモード)、モデルの検出、エンドツーエンドの接続テスト、値引き交渉のみモードまたはフルサービスモード、商品ごとの有効化/無効化と商品固有の参考資料、カスタムプロンプト、値引き交渉の回数、割引の上限。任意で、ローカルに記録された購入者の注文段階を AI に渡せます。 |
| Agent 返信 | どのキーワードにも一致しない購入者メッセージを、自前の外部 HTTP エージェントへ転送し(プロトコル v1、任意の Bearer トークン、時間のかかる返信のポーリングに対応)、エージェントのテキストまたは画像の返信を送信します。エージェントは購入者の注文段階を受け取り、コンテンツの納品後に発送確認を要求することもできます。エージェントがメッセージを処理しない場合は、AI 返信とデフォルト返信にフォールバックします。プロトコルは選択可能です。v1 のほか、ユーザーが指定したアドレスで Dify(クラウドまたはセルフホスト)や FastGPT のワークフローエージェントに接続する(会話の記憶はプラットフォーム側が保持)ことも、OpenAI 互換または Anthropic のモデル API を直接呼び出す(単一リクエスト、購入者の画像を添付)こともできます。複数のチャットに分割された購入者メッセージは、設定可能な待機時間ごとに 1 つのリクエストへまとめられます。 |
| 商品グループ | 商品をグループ化し、グループごとに専用の Agent 返信設定を割り当てます。一括割り当てと、テンプレートから出品した商品の自動グループ化に対応します。グループに属さない商品と未設定のグループでは、アカウントレベルの Agent を使用します。 |
| 手動引き継ぎ | 購入者に自分で返信すると、その会話の自動返信(AI のみ、またはすべて)が設定した時間だけ一時停止します。購入者が有人対応を求めたときに、キーワードルールで通知を受け取ることもできます。 |
| ライト/ダークテーマ | システム連動、ライト、ダークの各テーマを、サイドバーまたはモバイルの「その他」ドロワーから切り替えられ、ブラウザごとに記憶されます。ブランドカラーの青は共通で、ダークテーマの背景はニュートラルグレーです。 |
| ダッシュボードと売上 | 稼働中のアカウント、注文、収益、カード在庫に加え、期間別の売上統計。 |
| ランタイムログ | 管理者専用のインメモリログビューアー。レベル、ソース、キーワードで絞り込めます。各エントリには呼び出し元、ルート、実行、リクエストの ID が含まれ、機密情報はマスクされます。 |
| リクエストのペース制御 | アカウントごとの MTOP のペース制御、リスク管理が作動すると停止する上限付きバッチ、およびリスク検知後に自動レビュー・「小红花」リクエスト・商品のリフレッシュをアカウント単位でブロックする機能。 |
| セキュリティセンター | 有効な各アカウントの闲气(Xianqi)スコアと違反記録を出品者ワークベンチのセキュリティセンターから読み取り、新しい違反を検出すると通知します(違反番号で重複を排除し、最初に成功したポーリングではベースラインの確立のみを行います)。 |
| 通知 | Bark、DingTalk、Feishu、WeCom、Telegram、メール、カスタム Webhook、および Agent イベントチャネル。 |
| AI Agent による操作 | `ydxianyu-cli`(`npm install -g @ydisks/ydxianyu-cli`、正式リリースとともに公開)と、シェルを使用できるエージェント向けのオペレーター Skill、署名付きの Agent イベントプッシュ、監査付きのトークンごとの時間あたり書き込み上限。[AI Agent のアクセス](docs/wiki/AI-Agent-CLI.md) を参照してください。 |
| ストレージとセキュリティ | SQLite/MySQL/PostgreSQL、組み込みの Goose マイグレーション、AES-256-GCM による機密フィールドの暗号化、ログのマスキング、送信先アドレスの検証。 |
| LAN アクセス | デスクトップインストーラー版では、ネットワーク上の他のデバイスに管理ページへのアクセスを許可するかどうかを「システム設定」で選択できます(デフォルトはローカルのみ。サービスの再起動後に適用されます)。 |
| コンテナデプロイ | PostgreSQL 17、ヘルスチェック、永続ボリューム、マルチアーキテクチャ対応の GHCR イメージ。 |

## アーキテクチャ

~~~mermaid
flowchart LR
    UI["React admin console"] --> API["Go / chi HTTP API"]
    API --> Store["SQLite / MySQL / PostgreSQL"]
    API --> Manager["Account manager"]
    Manager --> Engine["Per-account runtime"]
    Engine --> WS["Xianyu WebSocket"]
    Engine --> MTOP["Xianyu MTOP"]
    Engine --> Automation["Automation center"]
    Automation --> Notify["Notification channels"]
    Engine -. "browser capability" .-> Chromium["Playwright / Chromium"]
~~~

主な責務:

- internal/composition: 本番環境における唯一のコンポジションルート
- internal/application: ユースケースのオーケストレーション、所有権の確認、トランザクション、補償処理
- internal/xianyu: ログインプロトコル、Cookie、MTOP、WebSocket、メッセージプロトコル
- internal/engine: アカウントごとのライフサイクル、メッセージ処理、返信、納品
- internal/automation: 納品、レビュー特典、リマインダー、スケジューリング
- internal/browser: Chromium の自動化、ブラウザフィンガープリントの読み取り、トークンスライダー機能
- internal/db: データベースアクセス、暗号化、方言別のマイグレーション、リポジトリ
- internal/server: HTTP/SPA トランスポート、管理画面の認証、組み込みのフロントエンドアセット

## スクリーンショット

![アカウント管理](https://raw.githubusercontent.com/Christ9038/Ydisks-Xianyu-Helper/main/docs/img/preview_account.png)

![インスタントメッセージ](https://raw.githubusercontent.com/Christ9038/Ydisks-Xianyu-Helper/main/docs/img/preview_im.png)

![自動化](https://raw.githubusercontent.com/Christ9038/Ydisks-Xianyu-Helper/main/docs/img/preview_auto.png)

## クイックスタート

### Docker Compose(推奨)

Docker Compose は Linux x86_64、Linux ARM64、Apple Silicon に対応しています。Docker Engine または Docker Desktop と、Docker Compose v2 が必要です。

~~~bash
git clone https://github.com/Christ9038/Ydisks-Xianyu-Helper.git
cd Ydisks-Xianyu-Helper
cp .env.example .env
~~~

.env で、少なくとも POSTGRES_DB、POSTGRES_USER、POSTGRES_PASSWORD、DATABASE_URL、XIANYU_DATA_KEY、XIANYU_ADMIN_PASSWORD を設定します。

~~~dotenv
POSTGRES_DB=xianyu
POSTGRES_USER=xianyu
POSTGRES_PASSWORD=replace-with-a-strong-password
DATABASE_URL=postgres://xianyu:url-encoded-password@postgres:5432/xianyu?sslmode=disable
XIANYU_DATA_KEY=replace-with-a-long-lived-random-key
XIANYU_ADMIN_PASSWORD=replace-with-an-admin-password
~~~

ランダムな値は次のコマンドで生成します。

~~~bash
openssl rand -hex 24
openssl rand -base64 48
~~~

アプリケーションと PostgreSQL を起動します。

~~~bash
docker compose up -d
~~~

http://localhost:59188 を開き、設定した管理者パスワードを使って admin としてサインインします。Compose ファイルでは、PostgreSQL、アプリケーションデータ、ブラウザデータの永続ボリュームを使用します。アップグレードの前に、データベースと .env をバックアップしてください。

GHCR イメージが公開されている場合は、匿名で取得できます。イメージが非公開の場合は、read:packages 権限を持つ Personal Access Token で ghcr.io にログインしてください。

### ソースから実行

Go 1.26.4 または互換バージョン、npm を含む Node.js 24、Chromium のシステム依存関係が必要です。SQLite は任意です。

~~~bash
git clone https://github.com/Christ9038/Ydisks-Xianyu-Helper.git
cd Ydisks-Xianyu-Helper
npm --prefix frontend ci
npm --prefix frontend run build
go run ./cmd/server -db data/xianyu_data.db -addr 127.0.0.1:59188
~~~

データベースに管理者が存在しない場合、初回アクセス時に初期化フォームが表示されます。ヘッドレス環境や運用環境では、次のコマンドを使用します。

~~~bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'replace-with-a-strong-password'
~~~

フロントエンドは、ビルド時に Go の go:embed によって組み込まれます。フロントエンドを再ビルドした後は、Go サービスを再起動してください。

### デスクトップパッケージ

デスクトップパッケージには、バックエンドと Chromium を担う xianyu-server と、Windows のトレイまたは macOS のメニューバーを担う xianyu-tray が含まれています。対応する Playwright ドライバーと Chromium ランタイムも同梱されているため、別のブラウザをダウンロードする必要はありません。

| プラットフォーム | サービス | コントローラー | データとログ |
| --- | --- | --- | --- |
| Windows | YdisksXianyuHelper Windows サービス | xianyu-tray.exe | C:\ProgramData\YdisksXianyuHelper |
| macOS | com.ydisks.xianyu-helper.server LaunchAgent | Ydisks闲鱼助手.app メニューバープログラム | ~/Library/Application Support/YdisksXianyuHelper および ~/Library/Logs/YdisksXianyuHelper |
| Linux | ydisks-xianyu-helper.service systemd ユニット | デスクトップトレイなし | /var/lib/ydisks-xianyu-helper および /var/log/ydisks-xianyu-helper |

Windows と macOS のコントローラーは、確認中・起動中・正常・停止中の状態を表示し、バックエンドの制御とログディレクトリの表示ができます。コントローラーを終了すると、先にバックエンドが停止します。Linux では、アーキテクチャが一致する環境で install.sh を root として実行する必要があり、systemd を使用します。アンインストールしても、/var/lib/ydisks-xianyu-helper はデフォルトで保持されます。

正式リリースでは、Windows、macOS arm64/amd64、Linux amd64/arm64 のパッケージを提供します。リリースタグは v1.2.3 形式で、main を指している必要があります。リリースワークフローは、すべてのネイティブアーキテクチャのビルドとテスト、Chromium の起動、/health の確認を行い、production-release Environment の承認を待ってから、パッケージ、SHA256SUMS、Docker タグ、GitHub Release を公開します。Windows と macOS の署名には設定済みの証明書 Secrets が必要ですが、Linux には不要です。

ローカルでの macOS パッケージの作成:

~~~bash
npm ci --prefix frontend
npm run build --prefix frontend
mkdir -p dist/macos/arm64
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-server ./cmd/server
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/browser-install ./cmd/browser-install
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-tray ./cmd/tray
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/ydxianyu-cli ./cmd/ydxianyu-cli
packaging/macos/build-pkg.sh 0.0.0-local "$PWD/dist/macos" arm64
~~~

パッケージングスクリプトは、必要に応じてローカルの Playwright キャッシュから対応するランタイムファイルを準備します。Intel macOS の場合は amd64 を使用してください。署名 ID がない場合、生成されるのは未署名の pkg です。

デスクトップ版の初回起動時の URL は http://127.0.0.1:59188 です。Web ページで管理者パスワードを設定し、確認入力してください。-addr :59188 を使用するソース実行の例では、すべてのインターフェースで待ち受けます。ファイアウォール、セキュリティグループ、またはリバースプロキシでポートへのアクセスを制限してください。-no-browser は Chromium を利用できない場合にのみ使用してください。その場合、ブラウザフィンガープリントとトークンスライダーの機能は利用できなくなります。

## 初めて使うとき

1. 管理者としてサインインします。
2. 「アカウント管理」で、Xianyu アプリを使って QR コードをスキャンします。
3. 顔認証やセキュリティ認証は、必ず公式のフローで完了してください。
4. アカウントがオンラインになるまで待ってから、商品と注文を同期します。
5. 「カード在庫」で納品コンテンツを作成します。
6. 「自動化」で、商品、カード、仕様、トリガーを関連付けます。
7. 「チャット」で履歴を確認し、テキスト、絵文字、画像のメッセージをテストします。
8. 「アカウント管理」で自動レビューと毎日のリフレッシュを設定します。必要に応じて、「値引き成立待ち」段階向けの独立した値引き送料無料スイッチを有効にします(自動発送や発送確認の代わりにはなりません)。
9. 必要に応じて、キーワード返信、デフォルト返信、AI 返信、通知を設定します。

Go クライアントは現在、QR ログインのみに対応しています。Cookie、パスワード、QR コード、認証用 URL を他人と共有しないでください。

## 設定

データベース接続の優先順位は次のとおりです。

~~~text
DATABASE_URL > -db-url > -db
~~~

主な環境変数:

| 変数 | デフォルト | 説明 |
| --- | --- | --- |
| DATABASE_URL | 空 | SQLite、MySQL、または PostgreSQL の接続 URL。 |
| XIANYU_DATA_KEY | 空 | Cookie、パスワード、トークン、AI、SMTP、通知の認証情報に使用する長期的な暗号化キー。 |
| XIANYU_ADMIN_PASSWORD | 空 | Docker Compose での非対話的な管理者の初期化。 |
| XIANYU_UPLOAD_DIR | data/uploads | 一括出品のアップロードファイルと一時リソース。 |
| LOG_LEVEL | info | debug、info、warn、または error。 |
| LOG_FORMAT | text | text または json。 |
| BROWSER_HEADLESS | アカウントごと。Docker では true | ヘッドレス Chromium のオン/オフを強制します。 |
| PLAYWRIGHT_DRIVER_PATH | 自動検出 | Playwright ドライバーのディレクトリ。 |
| PLAYWRIGHT_BROWSERS_PATH | 自動検出。Docker では /ms-playwright | Chromium ランタイムのディレクトリ。 |
| PLAYWRIGHT_NODEJS_PATH | 自動検出 | Playwright が使用する Node.js 実行ファイル。 |
| PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH | 自動検出 | 必要な場合に使用する外部の Chromium 実行ファイル。 |
| PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD | ソース実行では false、Docker では true | ブラウザのダウンロードをスキップします。 |
| CAPTCHA_BROWSER_PROXY | 空 | トークン CAPTCHA 用 Chromium に使用する、認証情報を含まない http(s)、socks4、または socks5 プロキシ。 |
| CAPTCHA_IGNORE_CERT_ERRORS | false | 管理された TLS インスペクション環境でのみ true にしてください。 |
| TZ | システムのタイムゾーン。Docker では Asia/Shanghai | コンテナとログのタイムゾーン。 |
| XIANYU_PENDING_SHIP_CATCHUP | 有効 | `0` に設定すると、発送待ちの追いつき処理とチェックポイント再開のスキャンを停止します。 |
| XIANYU_CONTINUE_AFTER_UNCERTAIN | 有効 | メッセージ操作の結果が不確実な場合でも、その後の冪等な状態操作を許可します。`0` に設定すると、サーキットブレーカーによる遮断を維持します。 |

Docker Compose は COMPOSE_PROJECT_NAME、POSTGRES_IMAGE、POSTGRES_DB、POSTGRES_USER、POSTGRES_PASSWORD、XIANYU_IMAGE、XIANYU_BIND_ADDRESS、XIANYU_HTTP_PORT にも対応しています。本番環境では、XIANYU_IMAGE をリリースタグまたは SHA タグに固定してください。

主なコマンドラインオプションは、-db、-db-url、-addr、-web、-workdir、-playwright-runtime-root、-playwright-driver-dir、-playwright-browser-dir、-data-key-file、-secure、-no-browser、-log-level、-log-format、-v、-init-admin、-ensure-admin、-admin-email、-admin-password、-service、-version です。詳細な表と例は、[デプロイとデータベースの Wiki](docs/wiki/Deployment-and-Database.md) を参照してください。

管理コンソールは、アカウントの状態、自動化、テンプレート、返信ルール、AI 設定、値引き交渉の戦略、通知、ログ、管理者の認証情報をデータベースに保存します。外部の AI、SMTP、Webhook、リモート認証サービスへのデータ送信は、その信頼性とデータの流れを理解している場合にのみ行ってください。

## Docker の運用

デフォルトのイメージはマルチアーキテクチャに対応しています。

~~~text
ghcr.io/christ9038/ydisks-xianyu-helper:latest
├── linux/amd64
└── linux/arm64
~~~

dev ブランチからは、dev タグと sha-full-commit タグが公開されます。v1.2.3 タグからは、すべてのテスト、ネイティブ Chromium の起動、ヘルスチェック、デスクトップビルド、承認が完了した後に、v1.2.3、1.2.3、1.2、latest、sha-full-commit の各タグが公開されます。

~~~bash
docker compose up -d
docker compose ps
curl -fsS http://127.0.0.1:59188/health
docker compose logs --tail=200 app
~~~

ヘルスチェックのレスポンスには、status、database、version、commit、build_time が含まれます。バックアップを取ってから更新してください。

~~~bash
docker compose pull app
docker compose up -d
docker compose logs --tail=100 app
~~~

PostgreSQL のバックアップ:

~~~bash
set -a
. ./.env
set +a
docker compose exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  > "xianyu-$(date +%Y%m%d-%H%M%S).sql"
~~~

復元は、app を停止し、バックアップを検証してから行ってください。docker compose down ではボリュームが保持されます。down -v はデータベースとアプリケーションデータのボリュームを削除するため、本番環境では使用しないでください。HTTPS には Caddy、Nginx、Traefik、またはクラウドのロードバランサーを使用し、アプリケーションのコマンドに -secure を追加してください。

## 開発

リポジトリは、cmd/server、cmd/browser-install、cmd/tray、cmd/init-admin、cmd/dbverify、cmd/dbseed、internal/account、agentclient(外部 Agent プロトコル)、application、adapter、auth、automation、browser、chat、composition、db、deliverytemplate、engine、httpapi、keywordmatch、logging、netguard、notify、orderspec、reconciliation、renewal、server、uploadroot、webui、xianyu(テスト専用の MTOP プラットフォームシミュレーター internal/xianyu/mtop/mtopsim を含む)、api(OpenAPI コントラクト)、tools(アーキテクチャ、API、コメント、ドキュメントのチェック)、frontend、docs、packaging、scripts などの領域で構成されています。

ローカルで使用するコマンド:

~~~bash
go run ./cmd/server -db data/xianyu_data.db -addr :59188
npm --prefix frontend ci
npm --prefix frontend run dev
make frontend
make build
~~~

Vite の開発サーバーは http://localhost:3000 で利用でき、API リクエストを http://localhost:59188 にプロキシします。

品質チェック:

~~~bash
make fmt
make vet
make lint
make test
make smoke   # start the real binary and verify health, setup, login, core lists, the front page, and graceful exit
make cover
make api-check    # OpenAPI spec, route registration, and generated TypeScript drift
make docs-check   # docs/wiki facts (flags, environment variables, limits, EN/ZH alignment) match the code
make comments     # Chinese comment presence gate
make check        # fmt + architecture + API contract + docs + vet + lint + test + comments
npm --prefix frontend run typecheck
npm --prefix frontend test
npm --prefix frontend run build
./scripts/docker-full-test.sh
~~~

テストには、ローカルのフィクスチャ、httptest、モックアカウント、ローカルのブラウザページを使用してください。実際の認証情報は決して使用しないでください。

## トラブルシューティング

### 管理者の初期化

サービスを起動した後、管理ページを開きます。管理者が存在しない場合は、8 文字以上のパスワードを設定して確認入力すると、システムが admin を作成してサインインします。Docker Compose では、XIANYU_ADMIN_PASSWORD を空にできません。ヘッドレス環境やパスワードをリセットする場合は、次のコマンドを使用できます。

~~~bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'new-password'
~~~

### PostgreSQL への接続

POSTGRES_DB、POSTGRES_USER、POSTGRES_PASSWORD と DATABASE_URL の内容が一致していることを確認してください。Compose でのホスト名は localhost ではなく postgres です。パスワードに含まれる @、:、/、# などの文字は URL エンコードしてください。PostgreSQL の正常性は docker compose ps で確認します。

### Chromium または Playwright

対応するドライバーと Chromium ランタイムを含む、プロジェクトのイメージまたはスタンドアロンパッケージの使用を推奨します。ソースから実行する場合は、ドライバーとブラウザをダウンロードする権限が必要です。外部のブラウザを使用する場合は PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH を設定し、必要に応じて PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 を設定してください。コンテナには、十分な共有メモリと書き込み可能な browser_data ボリュームが必要です。

### アカウントのオフラインまたはセキュリティ認証

「アカウント管理」の状態と更新ログを確認し、Xianyu アプリで公式の認証を完了したうえで、サーバーの時刻、タイムゾーン、接続性を確認してください。1 つのアカウントを複数のインスタンスで実行しないでください。認証が繰り返される場合は、認証情報を消去してアカウントを無効にし、Xianyu の公式 Web 版で認証を完了して、しばらく待ってから再試行してください。

### XIANYU_DATA_KEY の紛失

これは想定されたセキュリティ動作です。元のキーを復元してください。復元できない場合は、再度ログインし、保護されていたキーを入力し直してください。本番データベースを消去したり、復号チェックを回避したりしないでください。

## セキュリティに関する推奨事項

- 管理コンソールは HTTPS 経由で公開し、信頼できるアクセス元に制限してください。
- 管理者、データベース、GHCR、AI、SMTP、通知サービスには、それぞれ別の強力な認証情報を使用してください。
- XIANYU_DATA_KEY は変更せず、データベースとともにオフラインでバックアップしてください。
- .env、データベースファイル、Cookie、QR コード、ログ、ブラウザデータ、API キー、Webhook トークンは決してコミットしないでください。
- PostgreSQL をバックアップし、復元をテストしてください。
- 本番環境では、バージョンまたは SHA のイメージタグを使用してください。
- 動作に異常がある場合は、アカウントを停止し、監査ログと更新ログを確認してください。
- 脆弱性は [SECURITY.md](SECURITY.md) に従って非公開で報告してください。

## コントリビューション

Issue または Pull Request を作成する前に、[CONTRIBUTING.md](CONTRIBUTING.md) をお読みください。コミュニティの主要言語は中国語ですが、英語でのコントリビューションも歓迎します。[行動規範](CODE_OF_CONDUCT.md) に従ってください。

提出する前に、無関係なトピックは独立したコミットに分け、プロトコル・データベース・重要な業務動作については対象を絞ったテストを追加し、make check とフロントエンドのテストを実行して、実在するアカウント、Cookie、注文、カード、キー、その他の機密データをすべて取り除いてください。

## ライセンス

[Apache License 2.0](LICENSE) の下でライセンスされています。Copyright © 2026 Christ9038。原著作物または派生著作物を配布する場合は、[NOTICE](NOTICE) と該当するライセンス表示を保持し、変更したファイルにはその旨を明示してください。

## 免責事項

本プロジェクトは、技術研究とセルフホスト型の管理機能を提供するものです。将来の Xianyu の変更への互換性、アカウントに対するリスク管理の判断、事業の継続性、データの完全性は保証しません。法令の遵守、プラットフォーム規則の遵守、アカウントの権限、バックアップ、アカウントの制限、取引上の紛争、データの損失、およびその他すべての結果について、利用者が単独で責任を負います。スパム、詐欺、不正アクセス、プラットフォームの制限の回避、または違法行為に使用しないでください。

## コミュニティサポート

本プロジェクトには、LINUX DO コミュニティから議論やフィードバックが寄せられています。

[LINUX DO コミュニティを見る](https://linux.do/)

### プロジェクトを支援する

本プロジェクトがお役に立ちましたら、BNB Smart Chain(BSC、BEP-20)上の USDT または USDC で継続的な開発をご支援いただけます。

`0xc7b77931af39e292bfcadef6228a067ad5a69e3a`

![BNB Smart Chain(BEP-20)の USDT・USDC 支援用 QR コード](docs/img/sponsor-bsc.png)

USDT または USDC は、必ず BNB Smart Chain(BEP-20)で送金してください。他のネットワークで送金すると、失われる可能性があります。
