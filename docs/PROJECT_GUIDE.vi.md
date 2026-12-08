# ANZ Training Project: Hướng dẫn học

Một bản hướng dẫn dễ hiểu về việc project này làm gì và được xây dựng như thế nào. Tài liệu được viết để bạn học xong rồi báo cáo lại cho manager.

Cách đọc: **Bắt đầu với cheat sheet ngay bên dưới**: nó được sắp xếp theo các câu hỏi mà manager nhiều khả năng sẽ hỏi ("cho tôi xem unit test", "tại sao chọn Docker image này", "xem log của Temporal ở đâu") và cho bạn biết cần mở file nào, chạy lệnh nào. Sau đó, phần 0 cho bạn bức tranh tổng thể và một bài nói 2 phút. Các phần 1–5 bao quát năm chủ đề của bạn (test, Temporal, Docker, bảo mật, API), phần 6 là database, phần 7 là Makefile, phần 8 là bảng thuật ngữ dùng trong các cuộc họp, và phần 9 liệt kê các câu hỏi manager có thể hỏi kèm câu trả lời. **Phần 10 là phần đi sâu vào thiết kế kỹ thuật** (concurrency, idempotency theo từng activity, WIF hết hạn, tại sao redeploy là một workflow riêng), có các ví dụ minh họa (10.5) và tham chiếu file/dòng cho các câu hỏi kiểu "cho tôi xem code". Phần 4.3 liệt kê các lỗ hổng bảo mật thật sự, và phần 1.3 giải thích các điểm yếu trong việc test. Hãy nắm rõ cả hai trước khi có người khác chỉ ra.

> Các con số trong file này (% coverage, số lượng test) được đo vào ngày 2026-11-30 trên branch `feat/temporal-cloud`, trong môi trường **không có Docker**. Xem phần 1.3 để biết điều đó có nghĩa là gì.

---

## Cheat sheet: các câu hỏi "cho tôi xem" từ manager

Manager của bạn nhiều khả năng sẽ yêu cầu bạn **mở code ra và chỉ cho xem**. Phần này được sắp xếp theo câu hỏi, kèm file chính xác cần mở (số dòng lấy từ branch `feat/temporal-cloud`, ngày 2026-11-30; chúng sẽ bị lệch nếu file thay đổi) và lệnh cần chạy. Chi tiết và giải thích nằm ở các phần 1 đến 7.

### Q1. "Unit test nằm ở đâu, và bạn dùng thư viện nào?"

**Trả lời:** Test nằm cạnh code dưới dạng các file `*_test.go` (35 file, 159 hàm test). Tôi dùng **chỉ thư viện chuẩn của Go**: `testing` để viết test và `net/http/httptest` để test các HTTP handler. Không có thư viện assertion như testify và không có công cụ sinh mock; thay vào đó tôi tự viết các **fake** nhỏ. Với integration test cho database tôi dùng **testcontainers-go** (khởi động một MySQL thật trong Docker).

| Thư viện | Dùng để | Bằng chứng |
|---|---|---|
| `testing` (stdlib) | viết và chạy test, subtest `t.Run` | được import bởi 33 trong 35 file test |
| `net/http/httptest` (stdlib) | gọi handler mà không cần mạng thật | `handler/*_test.go`, `helper/middlerware_test.go`, `service/github_test.go` |
| fake tự viết | thay thế MySQL, GitHub, Temporal | `internal/testutil/memstore.go`, `service/fakes_test.go`, `fakeWorkflowClient` trong `service/temporal_runner_test.go` |
| `testcontainers-go` v0.45.0 + `modules/mysql` | integration test với MySQL thật (cần Docker) | `go.mod` dòng 10-11; các file có `//go:build integration` |
| testify | **không dùng.** Nó chỉ xuất hiện trong `go.mod` dưới dạng `// indirect` (dòng 78) vì testcontainers kéo nó vào | |

Nếu anh ấy hỏi "tại sao không dùng testify?": thư viện chuẩn là đủ, ít dependency hơn, và đó là mặc định của cộng đồng Go. Thêm nó vào sau này cũng hợp lý để viết assertion ngắn hơn.

**Các file cần mở, theo thứ tự (từ đơn giản đến nâng cao):**

1. `crypto/aes_test.go:14` `TestCrypto_RoundTrip`: đơn giản nhất, mã hóa rồi giải mã. Thêm `:37` sai key / dữ liệu bị sửa đổi.
2. `helper/middlerware_test.go:11` `TestAPIKeyMiddleware`: một request giả đi qua bước kiểm tra API key.
3. `handler/project_test.go:113` `TestProjects_Create`: `httptest` + một runner giả và store trong bộ nhớ. Thêm `:133` validation, `:220` approve.
4. `service/temporal_runner_test.go:69` `TestRunner_Start_StartsWorkflowWithProjectIDAsWorkflowID`: một Temporal client giả ghi lại những gì được yêu cầu.
5. `temporal_conn_test.go:30` và `:57`: cấu hình Temporal Cloud, và "lỗi không bao giờ chứa API key".

**Chạy trực tiếp:**
```bash
go test ./crypto/ -v               # one package, verbose, instant
go test ./handler/ -run TestProjects_Create -v    # a single test by name
make test                          # everything, with coverage per package
```

### Q2. "Làm sao để xem test coverage?"

```bash
make test                                   # last column per package: "coverage: 75.1% of statements"
go test -coverprofile=coverage.out ./...    # write a coverage file
go tool cover -func=coverage.out | tail -1  # one number for the whole project (64.8% when I measured)
go tool cover -func=coverage.out            # per function
go tool cover -html=coverage.out            # opens a browser: green = executed, red = never executed
```
Hãy nói: **"Coverage là phần trăm các statement mà test thực thi. Của tôi là 64.8% tổng thể khi chưa tính các test database chạy bằng Docker; handler 80%, service 75%, helper 96%, crypto 91%."** Sau đó chủ động nêu các điểm yếu (phần 1.3): phần wiring trong `main.go`, bản thân hàm workflow của Temporal, và tầng database vốn cần Docker.

### Q3. "Cho tôi xem Dockerfile. Tại sao image này? Có image nhẹ hơn không?"

**Mở:** `Dockerfile` (31 dòng) và `docker-compose.yml` (69 dòng).

**Trả lời trong ba câu:** "Đây là build hai giai đoạn (two-stage). Stage 1 dùng `golang:1.26` (khớp với `go 1.26.0` trong `go.mod`) chỉ để biên dịch ra một static binary. Stage 2 là `debian:12-slim` vì app **chạy lệnh `git` lúc runtime** để clone và push code được sinh ra (`service/github.go:468`, `service/demo_generator.go:73`), nên image cuối cần git và CA certificate."

**Các lựa chọn nhẹ hơn và sự đánh đổi trung thực:** xem phần 3.4. Tóm tắt: **Alpine** là phương án thay thế nhẹ hơn thực tế (base nhỏ hơn khoảng 5 lần, `apk add git ca-certificates`). **distroless / scratch** còn nhỏ hơn nhưng không có git, nên chỉ dùng được nếu bỏ git khỏi app trước.

### Q4. "Bạn triển khai Temporal như thế nào, và xem log ở đâu?"

**Mở năm chỗ này, theo thứ tự:**

| # | File | Chỉ vào đâu |
|---|---|---|
| 1 | `main.go:177` và `:189` | `client.Dial(...)` kết nối tới Temporal; `service.StartWorkers(...)` khởi động worker **bên trong app** |
| 2 | `temporal_conn.go:19` | `temporalClientOptions`: đọc `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` (local so với Temporal Cloud) |
| 3 | `service/temporal_worker.go:20` | `StartWorkers`: hai worker, hai queue `anz-projects` và `anz-generate` (việc sinh code bị giới hạn 2 tác vụ cùng lúc) |
| 4 | `service/project_workflow.go:116` | `ProjectWorkflow`: workflow, từng bước một. `:206` `awaitApproval` (signal hoặc timer 24 giờ). `:232` `waitForDeploy`. `:38`, `:50`, `:59` các quy tắc retry |
| 5 | `service/activities.go` | các activity: những bước thật sự gọi GitHub, MySQL, deploy |
| 6 | `service/temporal_runner.go:36` | `execute` khởi động một workflow với **workflow ID = project ID**; `:59` `Approve` gửi signal |

**Trả lời:** "Mỗi project là một Temporal workflow. Workflow là bản kế hoạch (tạo repo, sinh code, chờ con người duyệt, merge, chờ kết quả deploy). Activity là phần việc thực sự. Temporal lưu lại mọi bước, nên nếu app khởi động lại thì lần chạy vẫn tiếp tục, và tôi có retry, timeout và lịch sử xem được mà không phải tự viết."

**Xem log ở đâu, ba chỗ:**

| Ở đâu | Lệnh / URL | Bạn thấy gì |
|---|---|---|
| Temporal Web UI | http://localhost:8233, tìm **Workflow ID = project ID**, mở tab **History** | mọi bước, retry, signal, timer, lỗi |
| Log của app | `make logs` hoặc `docker compose logs -f app` | những gì code Go đã in ra |
| Temporal CLI | `docker compose exec temporal temporal workflow list --address localhost:7233` | cùng dữ liệu đó trong terminal |

Làm demo: `make up` -> tạo một project qua API (phần 5) -> mở UI -> cho thấy workflow đang chờ ở timer approval -> gọi approve -> cho thấy signal trong History.

### Q5. "Cho tôi xem Makefile."

**Mở:** `Makefile` (93 dòng). Chạy `make help`. Hãy nói: "Đây là một menu các phím tắt để mọi developer dùng cùng một bộ lệnh." Sau đó chạy `make test` và `make vet`. Bốn nhóm cần nêu tên: **build/run, chất lượng (fmt, vet), test (test, test-race, integration), Docker và migration**. Danh sách đầy đủ ở phần 7. Hãy sẵn sàng nói rằng CI gọi `go` trực tiếp và không dùng Makefile.

### Q6. "Bạn xử lý concurrency (đồng thời) như thế nào?"

**Trả lời:** "Bốn lớp, mỗi lớp chặn một kiểu race khác nhau. (1) **Temporal**: workflow ID = project ID, nên lần chạy thứ hai cho cùng project bị từ chối (`temporal_runner.go:36`). (2) **Code workflow** chạy đơn luồng và signal được xếp hàng, nên trong đó không có lock. (3) **MySQL compare-and-set**: `UpdateProjectIf(id, fromStatus, fields)` (`repository/store.go:118`) là một câu `UPDATE ... WHERE id=? AND status=?`, và chỉ một bên ghi có thể thắng. (4) **Giới hạn worker**: việc sinh code bị giới hạn 2 tác vụ cùng lúc (`temporal_worker.go:33`)." Chi tiết và các điểm yếu: phần 10.1.

### Q7. "Workflow có idempotent không? Kể cả từng activity và từng bước nhỏ?"

**Trả lời:** "Temporal chạy activity theo kiểu **at-least-once** (ít nhất một lần), nên tôi làm cho mọi activity an toàn khi lặp lại. Phần lớn làm theo kiểu *kiểm tra rồi mới làm* hoặc *ghi một giá trị tuyệt đối*: CreateRepo tra cứu repo khi gặp lỗi 422, merge coi 'đã merge rồi' là thành công, PR được dùng lại, git push dùng force. Có một bước cố ý **không retry** (claim), và một bước không hoàn toàn idempotent (kích hoạt deploy, được cứu bởi concurrency group của GitHub). Nó an toàn khi lặp lại, nhưng không phải exactly-once (đúng một lần)." Bảng từng bước: phần 10.2.

### Q8. "Nếu thiết lập WIF (Workload Identity) ngay từ đầu thì nó có thể hết hạn trước khi deploy không?"

**Trả lời:** "Không. WIF pool, provider và IAM binding là **cấu hình không có hạn dùng**. Thứ có thời hạn ngắn là **token**, và nó được tạo **vào lúc deploy**, bên trong deploy job, bởi `google-github-actions/auth` (`templates/deploy.yml.tmpl`). Vì vậy việc chờ approval 24 giờ, hay redeploy sau nhiều tháng, đều không sao. Nó chỉ hỏng nếu ai đó **thay đổi** thiết lập (xóa binding hoặc provider, đổi tên repo, đổi danh sách owner được phép). Credential thật sự có thể hết hạn là **GitHub token** của người dùng." Phần 10.3.

### Q9. "Tại sao redeploy là một workflow riêng? Nó không nên nằm trong workflow chính sao?"

**Trả lời:** "Vào lúc có thể redeploy, workflow chính đã **kết thúc rồi** (status `success`, hoặc `failed` sau khi merge). Một lần redeploy thủ công có thể đến sau nhiều ngày, nên workflow chính không thể cứ chờ mãi, và nó còn cần một vòng lặp cùng `continue-as-new`. Tôi dùng một workflow thứ hai ngắn với **cùng workflow ID**, nhờ đó webhook, quy tắc 'mỗi lúc chỉ một lần chạy' và việc tìm kiếm trên UI đều tiếp tục hoạt động, và chúng **dùng chung code chờ deploy** (`waitForDeploy`). Đây là một sự đánh đổi, và phương án thay thế cũng là một lựa chọn hợp lệ." Phần 10.4.

### Những câu hỏi bạn không nên bị bất ngờ

- **"Con số coverage của bạn là bao nhiêu?"** 64.8% tổng thể, kèm các lý do ở trên.
- **"Temporal workflow có được test không?"** Không bằng test tự động. Các activity và runner thì có; bản thân workflow được kiểm tra bằng checklist thủ công 8 bước (`docs/temporal.md`). Bước tiếp theo: package `testsuite` của Temporal.
- **"Các secret nằm ở đâu?"** `.env` ở local (bị git bỏ qua, không nằm trong image), Secret Manager ở production. Xem phần 4, bao gồm cả các điểm yếu.

---

## 0. Bức tranh tổng thể

### Sản phẩm làm gì

Đây là một **nền tảng AI App Builder**. Người dùng gửi một prompt dạng văn bản ("build me a todo app"). Sau đó nền tảng:

1. Tạo một **GitHub repository** cho người dùng.
2. Sinh code (dùng **Claude**, hoặc ở chế độ demo thì clone một template repo) và mở một **Pull Request**.
3. **Chờ một con người duyệt (approve)** PR.
4. **Merge** nó, việc này kích hoạt **GitHub Actions** trong repo được sinh ra để build và deploy app lên **Google Cloud Run**.
5. Báo kết quả (live URL hoặc lỗi) về lại nền tảng.

Đây là một quy trình dài: từ vài phút đến một giờ, cộng thêm thời gian chờ con người tối đa 24 giờ. Độ dài đó chính là lý do Temporal có mặt trong project (phần 2).

### Tech stack

| Tầng | Công nghệ | Tại sao |
|---|---|---|
| Ngôn ngữ | Go 1.26 | Một static binary duy nhất, deploy đơn giản |
| HTTP | Thư viện chuẩn Go `net/http` (`ServeMux`) | Không dùng framework |
| Database | MySQL 8 qua GORM, migration qua goose | Lưu users, integrations, projects |
| Orchestration (điều phối) | Temporal (Go SDK) | Workflow chạy dài và bền vững (durable) |
| Cloud | Google Cloud Run, Secret Manager, Artifact Registry, Cloud SQL | Hosting và secret |
| CI/CD | GitHub Actions | Test, build image, deploy |
| Container | Docker, Docker Compose | Đóng gói cho local và production |

### Cấu trúc code

```
main.go             entry point: commands "serve" and "migrate"
standalone.go       fallback tiny web page when no database is configured
temporal_conn.go    builds the Temporal connection from environment variables
handler/            HTTP layer: read request, validate, write response
service/            business logic + Temporal workflow/activities + GitHub/GCP/Claude clients
repository/         database access (the "Store")
model/              data structures (User, Project, UserIntegration) and error values
crypto/             AES-256-GCM encryption of stored credentials
helper/             API-key middleware, webhook secret derivation, validation, IDs
database/           DB connection + goose migrations (SQL files)
templates/          files written into generated repos (deploy workflow, service.yml)
internal/testutil/  in-memory fakes and DB helpers shared by tests
scripts/            render-service.py (CI), grant-platform-roles.sh, e2e script
docs/               Temporal guides, design specs, deploy setup
```

Các tầng chỉ gọi xuống phía dưới: `handler -> service -> repository -> database`. Một handler không bao giờ chạm vào SQL, và repository không bao giờ biết về HTTP. Cách này gọi là **layered architecture** (kiến trúc phân tầng) hay "separation of concerns" (tách biệt các mối quan tâm).

### Bài nói hai phút cho manager

> "Project là một backend Go biến một prompt thành một GitHub repo, một pull request đã được review và một app Cloud Run đã được deploy. Vì việc đó mất nhiều thời gian và có bước con người duyệt, tôi chạy mỗi project như một **Temporal workflow** để nó sống sót qua các lần restart và có sẵn retry và timeout. Code được phủ bởi khoảng **160 unit test và integration test, ~65% statement coverage** tổng thể (cao hơn ở handler/service/crypto/helper); CI chạy vet, unit test và integration test trên mỗi PR. Nó được đóng gói thành **Docker image multi-stage** chạy bằng user không phải root, và được deploy lên Cloud Run từ GitHub Actions bằng **Workload Identity** (không có cloud key dài hạn). Credential của người dùng được lưu **mã hóa AES-256-GCM**, và các secret thật ở production lấy từ **Secret Manager**. Có 10 HTTP endpoint, tất cả được bảo vệ bằng API key ngoại trừ deploy webhook, vốn dùng một HMAC secret riêng cho từng project."

---

## 1. Unit test và test coverage

### 1.1 Test theo "chuẩn Go" là gì

Go có sẵn tính năng test. Bạn không cần cài framework.

- Một file test kết thúc bằng `_test.go` và nằm **cạnh code mà nó kiểm tra** (`crypto/aes.go` và `crypto/aes_test.go`).
- Một test là một hàm có tên `TestSomething(t *testing.T)`.
- Bạn làm test thất bại bằng `t.Errorf(...)` (chạy tiếp) hoặc `t.Fatalf(...)` (dừng ngay).
- Chạy tất cả bằng `go test ./...`.
- **Subtest** dùng `t.Run("name", func(t *testing.T){...})`. Project này dùng chúng một cách hạn chế (8 chỗ).

### 1.2 Test được tổ chức như thế nào ở đây

| Sự kiện | Giá trị |
|---|---|
| File test | 35 (`*_test.go`) |
| Hàm test | 159 |
| Code test so với code production | ~5,260 dòng so với ~4,617 dòng (code test nhiều hơn code thật) |
| Package có test | cả 10 package có code |

Các pattern bạn sẽ thấy, kèm thuật ngữ nên dùng:

1. **External test package** (`package handler_test`, không phải `package handler`). Test chỉ có thể dùng public API, đúng như một bên gọi thật. Khi một test cần một hàm private, `service/export_test.go` export lại nó (`var FailureMessage = failureMessage`). Đây là một mẹo chuẩn của Go.
2. **Interface + fake (test double).** Handler không phụ thuộc vào database thật. Chúng phụ thuộc vào các interface nhỏ như `ProjectStore` và `ProjectRunner`. Test truyền vào các **fake** thay thế:
   - `internal/testutil/memstore.go` là một store trong bộ nhớ (một map thay cho MySQL).
   - `service/fakes_test.go` có `fakeHost` (giả làm GitHub) và những thứ tương tự.
   - `service/temporal_runner_test.go` có `fakeWorkflowClient`, ghi lại "tôi sẽ yêu cầu Temporal làm gì" mà không cần Temporal server.
   - Các kiểm tra lúc compile như `var _ handler.ProjectStore = (*repository.Store)(nil)` đảm bảo store thật vẫn thỏa mãn interface mà fake đang đóng vai.
3. **`httptest`.** HTTP handler được test bằng `net/http/httptest` của Go: tạo một request giả, gọi handler, kiểm tra status code và body. Không cần mạng thật.
4. **Build tag cho integration test.** Hai file bắt đầu bằng `//go:build integration`. Chúng chỉ chạy với `go test -tags=integration ./...` và dùng **testcontainers** để khởi động một MySQL thật trong Docker. `go test ./...` thông thường sẽ bỏ qua chúng.
5. **Một live test** (`service/deploy_live_test.go`) tồn tại cho các lời gọi GCP/GitHub thật và là opt-in (không nằm trong các lần chạy thông thường).

### 1.3 Test coverage

**Coverage** = phần trăm các **statement** của code đã được thực thi trong lúc test chạy. Nó do chính Go đo: `go test -cover ./...`.

Kết quả đo (không có Docker, nên integration test không chạy):

| Package | Coverage | Ghi chú |
|---|---|---|
| `helper` | 96.0% | middleware, derive secret, validation |
| `crypto` | 90.6% | mã hóa |
| `handler` | 80.2% | toàn bộ HTTP handler |
| `service` | 75.1% | business logic, activity của workflow, client GitHub/GCP |
| `database` | 32.3% | phần còn lại cần MySQL thật |
| `internal/testutil` | 31.1% | helper cho test, không phải code sản phẩm |
| `main` (root) | 9.6% | phần wiring trong `main()`, khó unit test |
| `repository` | 1.8% | **gần như toàn bộ chỉ được thực thi bởi integration test** |
| `model`, `templates` | không có statement / n/a | định nghĩa dữ liệu |
| **Tổng** | **64.8%** | |

**Lưu ý quan trọng cần nói thẳng:** `repository` và một phần `database` trông như gần như chưa được test ở đây chỉ vì test của chúng cần Docker (MySQL thật) và Docker không có sẵn khi tôi đo. Trong CI (`ci-cd.yml`) bước integration có chạy chúng. Cách trình bày trung thực: *"unit coverage là 64.8%; tầng database được phủ bởi các integration test chạy bằng Docker, mà tôi nên đo lại trên một máy có Docker."*

#### Các lệnh

```bash
make test                # go test -v -cover ./...        (unit tests + coverage %)
make test-race           # go test -race ./...            (detects data races between goroutines)
make integration         # go test -v -tags=integration ./...   (needs Docker)
make test-all            # both
make vet                 # go vet ./...                   (static analysis)

# See WHICH lines are not covered, in a browser:
go test -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
go tool cover -func=coverage.out | sort -k3 -n | head    # least-covered functions first
```

Lưu ý: `coverage.out` và `bin/` được liệt kê trong `.dockerignore` nhưng **không** nằm trong `.gitignore`, vì vậy hãy xóa `coverage.out` trước khi commit (hoặc thêm nó vào `.gitignore`).

#### Coverage cho bạn biết gì và không cho bạn biết gì

- Coverage 80% **không** có nghĩa là ít bug 80%. Nó chỉ nói rằng 80% số dòng đã được chạy. Một test không có assertion nào vẫn làm tăng coverage.
- Nó là tín hiệu tốt để tìm **code chưa được test**, không phải để chứng minh **chất lượng**.
- Project này nhắm tới các assertion có ý nghĩa về hành vi (status code, chuyển trạng thái, ánh xạ lỗi), chứ không nhắm tới một con số mục tiêu. Xem `docs/superpowers/specs/2026-11-26-unit-test-coverage-design.md` để biết lý lẽ ban đầu.

#### Ngoại lệ lớn: Temporal workflow không có test tự động

`docs/temporal.md` nói thẳng: *"The workflow itself has no automated tests (ordering, timers and signals are checked by running it)."* Các **activity** (các bước) được unit test, và **runner** (code khởi động và gửi signal cho workflow) được unit test bằng một client giả. Nhưng bản thân hàm workflow (`ProjectWorkflow`: thứ tự các bước, timer 24 giờ, signal) được kiểm chứng bằng một checklist thủ công gồm 8 mục trong `docs/temporal.md`. Temporal cung cấp một môi trường test cho việc này (`go.temporal.io/sdk/testsuite`), và nó **chưa được dùng**. Đó là cải tiến tốt nhất duy nhất để đề xuất.

### 1.4 CI: những gì chạy tự động

`.github/workflows/ci-cd.yml`, trên mỗi lần push lên `main` và mỗi pull request:

1. `go vet ./...` (kiểm tra tĩnh)
2. `go test -v ./...` (unit test)
3. `go test -v -tags=integration ./...` (integration test, MySQL trong Docker)
4. `docker build` (image còn build được không?)
5. Chỉ trên `main`: push image, render `service.yml`, deploy lên Cloud Run.

Vì vậy một PR không thể hiện màu xanh trừ khi test pass và image build được.

---

## 2. Triển khai Temporal

### 2.1 Vấn đề mà Temporal giải quyết

Nếu không có Temporal, một job chạy lâu chỉ là một goroutine trong server. Nếu server restart hoặc crash thì job bị mất. Bạn phải tự viết retry (thử lại), timer (bộ hẹn giờ), trạng thái "chờ duyệt" và cơ chế phục hồi. Lịch sử git cho thấy dự án từng làm theo cách này ("the old in-process semaphore", "the old DeployWatchdog").

**Temporal** là một engine **durable execution** (thực thi bền vững). Bạn viết quy trình như code Go bình thường (một **workflow**). Temporal ghi lại mọi bước vào database (gọi là **event history**), nên nếu worker chết, một worker khác sẽ **replay** (chạy lại) history đó và tiếp tục đúng chỗ đã dừng.

### 2.2 Từ vựng

| Thuật ngữ | Ý nghĩa trong dự án này |
|---|---|
| **Workflow** | Hàm điều phối (orchestration). `ProjectWorkflow` và `RedeployWorkflow` trong `service/project_workflow.go`. Phải **deterministic** (tất định): không dùng `time.Now`, không I/O, không random. |
| **Activity** | Một bước đơn lẻ làm việc thật hoặc I/O: gọi GitHub, ghi MySQL, deploy. Là các method của `Activities` trong `service/activities.go`. Có thể lỗi và được retry. |
| **Worker** | Tiến trình hỏi Temporal xem có việc không (poll) và chạy workflow/activity. Ở đây **chính app chạy worker** (`service.StartWorkers` trong `main.go`). |
| **Task queue** | Hàng đợi có tên mà worker lắng nghe. Có hai hàng: `anz-projects` và `anz-generate`. |
| **Signal** | Thông điệp gửi từ bên ngoài vào một workflow đang chạy. `approve`, `deploy-progress`, `deploy-result`. |
| **Namespace** | Vùng cô lập bên trong một Temporal server. Local: `default`. |
| **Workflow ID** | Tên duy nhất của một lần chạy. **Ở đây nó bằng project ID**, điều này cũng ngăn việc có hai run cho một project. |
| **Event history** | Danh sách ghi lại mọi việc đã xảy ra trong một run. Đây là thứ bạn thấy trên UI. |
| **Retry policy** | Quy tắc retry một activity bị lỗi (số lần thử, backoff). |
| **Heartbeat** | Activity báo cho Temporal "tôi vẫn còn sống" trong lúc làm việc lâu. |
| **Human-in-the-loop (HITL)** | Workflow tạm dừng cho đến khi một người hành động (cổng duyệt). |

### 2.3 Luồng của một project

```
POST /api/projects
   |  stores project row (status = pending), starts workflow with ID = project ID, returns 202
   v
ProjectWorkflow
  1. ClaimProject            compare-and-set in MySQL: pending -> generating (so only one run owns it)
  2. PrepareAndCreateRepo    create the GitHub repo (and GCP setup in deploy mode)
  3. GenerateAndOpenPR       on queue "anz-generate": generate code, run tests, push, open PR
  4. UpdateProject           status = waiting_for_approval, store pr_url
  5. awaitApproval           PAUSE: wait for signal "approve" OR 24h timer  <-- human-in-the-loop
  6. MergePR                 merge to main; GitHub Actions in that repo now builds + deploys
  7. waitForDeploy           wait for signals "deploy-progress"/"deploy-result" from the webhook
                             (inactivity timer: DEPLOY_TIMEOUT; each progress signal resets it)
  any failure -> markFailed  records error_message in MySQL
```

`RedeployWorkflow` là phiên bản ngắn: claim (nhận quyền xử lý), trigger deploy, chờ kết quả.

### 2.4 Các quyết định thiết kế đáng biết (và đáng nói)

- **Hai task queue.** `anz-generate` bị giới hạn đồng thời tối đa 2 (`MaxConcurrentActivityExecutionSize`) vì sinh code nặng và tốn tiền; các bước nhẹ về GitHub/MySQL chạy tự do trên `anz-projects`.
- **Retry policy khác nhau cho từng loại bước** (`project_workflow.go`):
  - activity *light* (nhẹ): 3 lần thử, exponential backoff (thời gian chờ tăng theo cấp số nhân) 2s -> 30s;
  - activity *claim*: **chỉ 1 lần thử**, vì nếu retry sau khi mất phản hồi, nó sẽ thấy trạng thái đã đổi và báo sai là "owned by another run" (đã có run khác sở hữu);
  - *generate*: timeout 60 phút, 2 lần thử, heartbeat mỗi phút;
  - *watch deploy*: 3 lần thử, an toàn khi lặp lại.
- **Không có secret trong workflow history.** Input của activity chỉ chứa ID và cờ (flag). Mỗi activity tự load và giải mã credential bên trong worker. Mục 6 của checklist thủ công xác nhận GitHub token không bao giờ xuất hiện trên Temporal UI.
- **MySQL vẫn là read model (mô hình đọc).** `GET /api/projects/{id}` đọc MySQL, không đọc Temporal. Workflow cập nhật MySQL trong quá trình chạy. Temporal là engine, MySQL là thứ API hiển thị.
- **Activity idempotent.** Chạy lại "create repo" hoặc "merge PR" sau một lần crash không bị lỗi "already exists" (đã sửa trong commit `1dd0bc8`).
- **Graceful shutdown (tắt êm).** Khi nhận SIGTERM, server ngừng nhận request và worker xả nốt việc tối đa 30 s. Các run bị ngắt sẽ tiếp tục ở lần khởi động sau.
- **Thông báo lỗi được làm sạch** (`failureMessage`): phần text bọc của Temporal bị bỏ đi, timeout có thông báo thân thiện.

### 2.5 Chạy Temporal và xem log, UI

Chạy local (dev server tự host bên trong Docker Compose):

```bash
make up                          # starts mysql, temporal, app
```

| Gì | Ở đâu |
|---|---|
| **Temporal Web UI** | http://localhost:8233 (namespace `default`) |
| Temporal gRPC (app kết nối vào đây) | `localhost:7233` (trong compose: `temporal:7233`) |
| API của app | http://localhost:9090 (compose map 9090 -> 8080) |

Có **ba nơi để xem** và mỗi nơi cho thấy một thứ khác nhau. Biết mở cái nào là kỹ năng then chốt:

**A. Temporal Web UI (workflow đã xảy ra những gì)**
1. Mở http://localhost:8233 -> **Workflows**.
2. Tìm theo **Workflow ID = project ID của bạn** (`id` do `POST /api/projects` trả về).
3. Mở run đó. Tab **History** là danh sách sự kiện (WorkflowExecutionStarted, ActivityTaskScheduled, ActivityTaskCompleted, SignalReceived, TimerStarted...). Chuyển giữa các chế độ xem **Compact / Timeline / Full JSON**.
4. Một activity lỗi sẽ hiện lỗi, số lần thử và stack trace. Một run đang chờ sẽ hiện timer đang chờ hoặc activity đang chờ.
5. Mục **Pending Activities** hiện các lần retry đang diễn ra.
6. **Workers** / chế độ xem task queue: bấm vào task queue (`anz-projects`) để xác nhận có worker đang poll. Không có worker = workflow bị kẹt ở "Running" mà không có gì xảy ra.

**B. Log của ứng dụng (code Go in ra gì, kể cả lỗi bên trong activity)**

```bash
make logs                          # = docker compose logs -f   (all services)
docker compose logs -f app         # only the app
docker compose logs -f temporal    # only the Temporal server
```

Đối chiếu hai góc nhìn bằng **project ID**; các dòng log như `record failure`, `webhook signal ... for <id>` đều có ID này.

**C. Temporal CLI (cùng dữ liệu như UI, nhưng từ terminal)**

Image trong compose đã có sẵn CLI `temporal`:

```bash
docker compose exec temporal temporal workflow list --address localhost:7233
docker compose exec temporal temporal workflow show --workflow-id <project-id> --address localhost:7233
docker compose exec temporal temporal workflow describe --workflow-id <project-id> --address localhost:7233
# send the approval signal by hand (same as the API's approve):
docker compose exec temporal temporal workflow signal --workflow-id <project-id> --name approve --address localhost:7233
```

Dùng `temporal workflow --help` để xác nhận các flag cho phiên bản CLI của bạn.

**Công thức debug: "project của tôi bị kẹt"**
1. `GET /api/projects/{id}` -> ghi lại `status` và `current_step`.
2. UI -> workflow ID đó. Nó đang **Running**, **Failed** hay **Completed**?
3. Nếu Running với một **pending timer**: nó đang chờ (duyệt 24h, hoặc deploy im lặng quá lâu). Nếu là `waiting_for_approval`, hãy gọi approve.
4. Nếu Running với **pending activity và attempt > 1**: nó đang retry; đọc lỗi gần nhất trên UI và dòng tương ứng trong `docker compose logs app`.
5. Nếu không có gì đang chờ và không có tiến triển: kiểm tra xem worker có đang poll task queue không.

### 2.6 Temporal Cloud (production trên Cloud Run)

Cloud Run không chạy được Temporal dev server, nên production kết nối tới **Temporal Cloud**. Thay đổi chỉ nằm ở cấu hình (`temporal_conn.go`, `docs/temporal-cloud.md`):

| Biến | Local | Cloud |
|---|---|---|
| `TEMPORAL_ADDRESS` | không đặt hoặc `temporal:7233` | `<region>.<cloud>.api.temporal.io:7233` |
| `TEMPORAL_NAMESPACE` | không đặt (`default`) | `<namespace>.<account id>` |
| `TEMPORAL_API_KEY` | không đặt (gRPC thường) | đặt -> **bật TLS 1.2+ và xác thực bằng API key** |

- Nếu chỉ đặt mỗi API key, app sẽ từ chối khởi động kèm thông báo nói rõ còn thiếu gì. Key không bao giờ được đưa vào thông báo lỗi (và có một unit test cho việc này, `temporal_conn_test.go`).
- Giao diện Cloud là **website của Temporal Cloud**, không phải localhost:8233. Cùng các màn hình, nhưng là namespace của bạn.
- `scripts/render-service.py` ép **minScale = 1** và CPU luôn được cấp phát, vì worker nằm trong app và phải liên tục poll giữa các request. Thay đổi `service.yml` chưa commit của bạn (`minScale: "0"` -> `"1"`) khớp với điều này. Lưu ý CI dù sao cũng ghi đè lại.
- `docs/temporal-cloud.md` nói thẳng: *"Not verified: this was written without access to a Temporal Cloud account or GCP."* Đừng nói là nó đã được chứng minh trong production.

---

## 3. Dockerfile và Docker Compose

### 3.1 Dockerfile (hai stage)

```dockerfile
# BUILD stage: golang:1.26, has the compiler (big image)
FROM golang:1.26 AS builder
COPY go.mod go.sum ./ ; RUN go mod download     # 1) deps first -> cached layer
COPY . . ; RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app .

# RUNTIME stage: debian:12-slim, small
FROM debian:12-slim
RUN apt-get install git ca-certificates ... && useradd --system --uid 10001 app
COPY --from=builder /app /app
USER app
EXPOSE 8080
ENTRYPOINT ["/app"]
CMD ["serve"]
```

Thuật ngữ và lý do:
- **Multi-stage build (build nhiều giai đoạn)**: compile trong image nặng, chỉ đưa file binary sang image nhẹ. Nhỏ hơn và ít công cụ hơn cho kẻ tấn công.
- **Layer caching (cache theo lớp)**: copy `go.mod`/`go.sum` và tải dependency *trước* khi copy source nghĩa là dependency chỉ được tải lại khi chúng thay đổi.
- **`CGO_ENABLED=0`**: binary hoàn toàn tĩnh, không phụ thuộc thư viện C.
- **`-ldflags="-s -w"`**: bỏ thông tin debug, binary nhỏ hơn.
- **`git` trong image runtime**: app thật sự chạy `git clone` và `git push` để tạo các repo được sinh ra. `ca-certificates` cần cho HTTPS tới GitHub và Google.
- **User không phải root** (`uid 10001`): nếu app bị xâm nhập, nó không có quyền root trong container.
- **`ENTRYPOINT` + `CMD`**: binary cố định, đối số mặc định `serve` có thể bị ghi đè (`docker run image migrate status`).
- `.dockerignore` giữ `.git`, `.env`, `*.md`, file compose và test binary ra khỏi build context, nên **`.env` không bao giờ bị copy vào image**.

### 3.2 docker-compose.yml (3 service)

| Service | Image | Port (host -> container) | Ghi chú |
|---|---|---|---|
| `db` | `mysql:8.0` | 6868 -> 3306 | Named volume `mysql_data` giữ dữ liệu; healthcheck dùng `mysqladmin ping` |
| `temporal` | `temporalio/temporal:1.10.1` | 7233 (gRPC), 8233 (Web UI) | Chạy `server start-dev` với file SQLite trên volume `temporal_data` |
| `app` | build từ `./Dockerfile` | 9090 -> 8080 | Lấy cấu hình từ environment, `TEMPORAL_ADDRESS: temporal:7233` |

Các khái niệm chính:
- **`depends_on` với `condition: service_healthy`**: `app` chỉ khởi động sau khi MySQL và Temporal vượt qua healthcheck, tránh lỗi "connection refused" lúc boot.
- **Tên service = hostname**: trong mạng compose, app truy cập MySQL ở host `db` và Temporal ở `temporal`.
- **Volumes** giữ dữ liệu qua `docker compose down` (dùng `down -v` để xoá sạch).
- **`${VAR}` / `${VAR:-}`**: giá trị lấy từ file `.env` của bạn; `:-` nghĩa là "rỗng nếu chưa đặt".
- **Port mapping** có dạng `HOST:CONTAINER`. Container luôn lắng nghe ở 8080; bạn truy cập qua 9090.

Những lưu ý cần nói thật:
- Service Temporal chạy với `user: "0:0"` (root) kèm comment "training setup only". Đừng mô tả nó là sẵn sàng cho production.
- `start-dev` là server phát triển một tiến trình với database dạng file; nó không có tính sẵn sàng cao (high availability).
- `ANTHROPIC_API_KEY` và `WEBHOOK_*` đi qua compose dưới dạng biến môi trường thường. Ổn cho local, không ổn cho production (production dùng Secret Manager, xem mục 4).

### 3.3 Các lệnh

```bash
make docker-build     # docker build -t anz-training .
make up               # docker compose up --build   (foreground)
make down             # stop
make logs             # follow logs
```

### 3.4 Vì sao chọn image này, và có image nhẹ hơn không?

**Builder: `golang:1.26`.** Phiên bản Go phải khớp với `go 1.26.0` trong `go.mod`. Stage này bị vứt đi, nên kích thước lớn của nó (chứa cả toolchain Go) không bao giờ đến production. Một builder `golang:1.26-alpine` cũng chạy được và tải nhanh hơn, nhưng không ảnh hưởng gì đến image cuối.

**Runtime: `debian:12-slim`.** Được chọn vì app khi chạy cần những thứ mà một image trần không có:

- chương trình **`git`**: app gọi nó qua shell (`service/github.go:468`, `service/demo_generator.go:73`) để clone template và push code đã sinh;
- **CA certificates**: cho HTTPS tới GitHub, Google và Temporal Cloud;
- một Linux bình thường có shell và package manager, giúp debug bên trong container dễ dàng (`docker exec -it ... sh`).

Bản thân binary Go hoàn toàn tĩnh (`CGO_ENABLED=0`), nên nó **không** cần glibc. Đó là lý do các image nhẹ hơn là khả thi.

| Image runtime | Kích thước base xấp xỉ* | Có git? | Đánh giá cho dự án này |
|---|---|---|---|
| `debian:12-slim` (hiện tại) | ~75 MB | qua `apt-get` | Chạy được, quen thuộc, lớn nhất trong các lựa chọn |
| `alpine` | ~7 MB | `apk add git ca-certificates` | **Nâng cấp thực tế tốt nhất.** Binary tĩnh chạy tốt. Rủi ro nhỏ: musl thay cho glibc chỉ quan trọng với chương trình dùng CGO và một vài trường hợp biên của `git`; hãy test một lần chạy demo đầy đủ |
| `gcr.io/distroless/static` | ~2 MB | không, không có shell, không có package manager | Chỉ khi bỏ `git` khỏi app (ví dụ dùng thư viện `go-git` hoặc GitHub API). Bề mặt tấn công nhỏ nhất, khó debug nhất |
| `scratch` | 0 MB | không | Giống distroless nhưng bạn phải tự copy CA certificates. Không thực tế ở đây |

\*Là con số công khai ước chừng, tôi không đo. Hãy đo kết quả thật bằng `docker build -t anz-training .` rồi `docker images anz-training`, và so sánh trước/sau khi thay đổi.

Image nhẹ hơn mang lại: pull nhanh hơn và cold start nhanh hơn trên Cloud Run, chi phí lưu trữ thấp hơn, ít package phải vá hơn (bề mặt tấn công nhỏ hơn). Nó không thay đổi cách app hoạt động.

**Các nhận xét thẳng thắn khác về Dockerfile hiện tại:**
- `debian:12-slim` và `golang:1.26` là **floating tag** (thay đổi theo thời gian). Ghim theo digest (`@sha256:...`) cho build có thể tái lập.
- Không có `HEALTHCHECK` (Cloud Run tự kiểm tra, nên không cần ở đó).
- Image runtime chỉ chứa `git` và CA certificates. Chế độ mặc định của app (sinh code thật bằng Claude) chạy **CLI `claude`** (`service/claude.go:46`, tên binary là `claude`), thứ này **không được cài** trong image. Vì vậy image này dành cho chế độ demo và deploy, tức clone một template, đó cũng là thứ Cloud Run dùng. Đừng nói container sinh code AI thật nếu chưa kiểm tra điều này.

### 3.5 Deploy lên Cloud Run (`service.yml`)

`service.yml` là định nghĩa service Cloud Run theo kiểu Knative. Các điểm cần biết:
- `minScale: 1`, `maxScale: 1`: đúng một instance luôn bật (cần cho Temporal worker nằm trong app).
- `cloudsql-instances`: Cloud Run kết nối tới **Cloud SQL** qua Unix socket (`DB_SOCKET_DIR`), không qua IP.
- `containerConcurrency: 80`, 1 CPU, 512 Mi, request timeout 300 s.
- Secret được tham chiếu bằng `secretKeyRef` (Secret Manager). Giá trị không nằm trong file.

---

## 4. Bảo mật (secret và key)

### 4.1 Kiểm kê: mọi secret, dùng để làm gì, nằm ở đâu

| Secret | Mục đích | Local | Production |
|---|---|---|---|
| `API_KEY` | Bảo vệ API (header `x-api-key`) | `.env` | Secret Manager |
| `DB_PASSWORD` (+ user/name) | Đăng nhập MySQL | `.env` | Secret Manager |
| `ENCRYPTION_MASTER_KEY` | Master key (32 byte) để mã hoá credential đã lưu của người dùng | `.env` | Secret Manager (do `render-service.py` thêm) |
| `WEBHOOK_SECRET` | Secret gốc để xác thực deploy webhook | env | env (chỉ khi ở chế độ webhook) |
| `ANTHROPIC_API_KEY` | Claude API | env | không áp dụng ở chế độ demo/deploy (clone template) |
| `TEMPORAL_API_KEY` | Đăng nhập Temporal Cloud | không đặt | Secret Manager |
| `GITHUB_TOKEN` | Dùng trong `.env` chỉ cho live test | `.env` | không dùng; token riêng của mỗi người dùng được lưu đã mã hoá |
| GitHub token của người dùng (PAT) | Tạo repo/PR thay mặt người dùng | không áp dụng | **Mã hoá AES-256-GCM trong MySQL** |

### 4.2 Các cơ chế (những gì thực sự đã được cài đặt)

1. **API key trên mọi route `/api/*`, cộng với `/users`** (`helper/middlerware.go`). Thiếu hoặc sai `x-api-key` trả về 401.
   - Lỗ hổng: nó so sánh bằng `!=`, không phải constant-time (webhook thì có dùng constant-time; xem mục 3 bên dưới). Rủi ro thấp nhưng là một góp ý review hợp lý.
2. **Mã hoá khi lưu (encryption at rest)** (`crypto/aes.go`): **AES-256-GCM**.
   - Key: 32 byte, chấp nhận dạng 64 ký tự hex hoặc base64.
   - Mỗi lần mã hoá dùng một **nonce ngẫu nhiên mới** (lưu cùng ciphertext). Kết quả là `base64(nonce || ciphertext || tag)`.
   - GCM là **authenticated encryption (mã hoá có xác thực)**: dữ liệu bị sửa hoặc key sai sẽ giải mã thất bại (`ErrInvalidCiphertext`) thay vì trả về dữ liệu rác.
   - Lưu trong `user_integrations.encrypted_credentials`; field Go được gắn tag `json:"-"` nên không bao giờ rò rỉ qua phản hồi API. `User.PasswordHash` cũng là `json:"-"`.
3. **Webhook secret theo từng project** (`helper/webhook.go`): `HMAC-SHA256(rootSecret, "deploy-webhook:" + projectID)`.
   - Secret được dẫn xuất (derived) này là thứ được ghi vào file workflow GitHub của project (người dùng đọc được). Nó chỉ xác thực được **đúng project đó**. Secret gốc không bao giờ rời khỏi server.
   - Webhook handler xác thực **trước** khi động đến database, so sánh theo **constant time** (`crypto/subtle`, hash cả hai vế trước để độ dài không bị lộ), và từ chối các giá trị `live_url` xấu (phải là https hợp lệ).
4. **Secret Manager** cho các giá trị production (`service.yml` dùng `secretKeyRef`; `render-service.py` thêm `ENCRYPTION_MASTER_KEY` và `TEMPORAL_API_KEY` dưới dạng tham chiếu, không bao giờ copy giá trị, và chỉ in ra tên).
5. **Workload Identity Federation (WIF)** cho CI/CD: GitHub Actions xác thực với Google Cloud bằng token ngắn hạn qua OIDC (`id-token: write` trong workflow). **Không có file JSON key của service account ở bất kỳ đâu.** Đây là thực hành tốt hiện đại; hãy nói ra điều này.
6. **Không có secret trong Temporal history**: input của activity chỉ chứa ID (mục 2.4).
7. **Làm cứng request (request hardening)**: `http.MaxBytesReader` giới hạn body (64 KB), giới hạn độ dài name và prompt, `ReadHeaderTimeout: 10s` trên server (chống tấn công slow-header), lỗi 500 trả về `"internal error"` chung chung còn chi tiết chỉ ghi vào log của server.
8. **Container**: user không phải root, `.dockerignore` loại `.env`.
9. **Cô lập giữa các người dùng**: `GET /api/projects/{id}` trả về **404** (không phải 403) với project của người khác, để không tiết lộ ID đó có tồn tại.
10. **TLS** tới Temporal Cloud (tối thiểu TLS 1.2) khi có API key.

### 4.3 Các lỗ hổng thật bạn cần biết (hãy nói trước khi người khác phát hiện)

- **Danh tính là một header.** API tin vào `X-User-ID`. Comment trong code nói *"Only safe behind the API-key middleware until real user auth exists."* Chỉ có một `API_KEY` dùng chung cho mọi người gọi; ai có nó đều có thể hành động như bất kỳ người dùng nào. Xác thực thật theo từng người dùng (JWT/OAuth/session) chưa được xây dựng. `users.password_hash` có trong schema nhưng không có endpoint đăng nhập.
- **`.env` từng bị commit một lần.** Commit `76de247` ("Initial commit") đã thêm một `.env` với 5 cấu hình DB; `5c1dcb8` đã xoá nó. Nó không còn trong cây hiện tại và giờ bị git-ignore, nhưng **vẫn đọc được trong lịch sử git của một repo GitHub trông như công khai** (`origin` = GitHub). Nếu các giá trị đó từng là thật, hãy **đổi (rotate) mật khẩu DB**. (Tôi chỉ xem tên key, không xem giá trị.)
- **`.env` local của bạn có `GITHUB_TOKEN`, `API_KEY` và `ENCRYPTION_MASTER_KEY` trông như thật.** Nó bị git bỏ qua và bị loại khỏi Docker image, như vậy là đúng. Chỉ cần đừng bao giờ dán nó vào chat hay ticket, và đừng bao giờ commit.
- **Mất hoặc đổi `ENCRYPTION_MASTER_KEY` khiến mọi credential đã lưu không thể giải mã.** Không có cơ chế đánh phiên bản hay xoay vòng (rotation) key. Hãy sao lưu nó trong Secret Manager.
- **`service.yml` được commit cùng project ID thật, tên instance Cloud SQL và email service account.** Đó là định danh, không phải secret, nhưng không nhằm để công khai. Hãy nhắc tới nếu repo là công khai.
- **Không có rate limiting (giới hạn tần suất)** trên bất kỳ endpoint nào.
- **MySQL được publish ở port host 6868 với cùng một mật khẩu cho root và user của app** trong compose. Chỉ là tiện lợi cho local.

---

## 5. Tài liệu tham khảo HTTP API

URL gốc local: `http://localhost:9090` (compose) hoặc `http://localhost:8080` (`make run`).

**Auth:** mọi route trừ `/api/webhooks/github` đều yêu cầu header `x-api-key: <API_KEY>`. Các route hành động thay mặt một người dùng còn yêu cầu `X-User-ID: <user id>`. Thiếu một trong hai cho **401**.

| # | Method | Path | Auth | Mục đích | Thành công | Lỗi thường gặp |
|---|---|---|---|---|---|---|
| 1 | POST | `/users` | API key | Tạo user `{email, name}` | 201 + user | 400 JSON sai, 409 email đã dùng, 422 validation |
| 2 | GET | `/users?email=` | API key | Tìm user theo email | 200 | 400 thiếu email, 404 |
| 3 | POST | `/api/integrations/github` | API key + `X-User-ID` | Lưu GitHub PAT của user (kiểm tra với GitHub, rồi lưu đã mã hoá) | 200 + `{provider, configured, owner}` | 422 thiếu token/bị GitHub từ chối, thiếu owner |
| 4 | POST | `/api/integrations` | API key + `X-User-ID` | Lưu một GCP integration (`project_id, region, wif_provider, service_account`, tuỳ chọn Anthropic key BYOK) | 200 + `{provider, configured, byok}` | 422 thiếu field bắt buộc / BYOK bị tắt, 502 secret store lỗi |
| 5 | GET | `/api/integrations` | API key + `X-User-ID` | Liệt kê các integration của user (không bao giờ trả về credential) | 200 | 401 |
| 6 | POST | `/api/projects` | API key + `X-User-ID` | Tạo project `{name, prompt}` và khởi động workflow của nó | **202 Accepted** | 422 name (tối đa 100) / prompt (tối đa 10000) / integration chưa cấu hình, 400 JSON sai |
| 7 | GET | `/api/projects/{id}` | API key + `X-User-ID` | Trạng thái project: `status`, `current_step`, `repo_url`, `pr_url`, `live_url`, `error_message` | 200 | 404 (cũng áp dụng cho project của user khác) |
| 8 | POST | `/api/projects/{id}/approve` | API key + `X-User-ID` | Mở cổng duyệt (gửi signal `approve`) | 202 | 404, 409 không đang chờ duyệt / run không còn hoạt động |
| 9 | POST | `/api/projects/{id}/deploy` | API key + `X-User-ID` | Redeploy thủ công một project đã merge | 202 | 404, 409 không thể deploy ở trạng thái hiện tại / đang chạy |
| 10 | POST | `/api/webhooks/github` | **`X-Webhook-Secret`** (HMAC theo project), không cần API key | Được GitHub Actions của repo được sinh ra gọi, kèm `{project_id, step}` (tiến độ) hoặc `{project_id, status: success/failed, live_url / error_message}` | 2xx (đường thành công chưa kiểm tra chi tiết) | 400 payload sai / live_url không phải https, 401 secret sai |

Các route 8, 9 và 10 chỉ tồn tại ở một số chế độ: webhook (10) chỉ được đăng ký khi có cấu hình webhook (không có ở chế độ repo-only hoặc demo, và không có ở chế độ deploy "polling").

**Các lệnh khác (không phải HTTP):**
```bash
go run . serve                # start the API + Temporal worker
go run . migrate up|status|down-to <version>     # same as make migrate-up etc.
```
Khi không cấu hình database, `serve` khởi động chế độ "standalone": `GET /` (trang HTML) và `GET /healthz` trả về `ok`. Đây là thứ mà một app được sinh ra hiển thị khi nó là bản clone của repo này.

### Ví dụ một phiên làm việc

```bash
export H='-H x-api-key:YOUR_KEY'

# 1. user
curl -s $H -X POST localhost:9090/users -d '{"email":"a@b.com","name":"A"}'
# 2. GitHub token for that user
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/integrations/github \
     -d '{"token":"ghp_xxx"}'
# 3. project (returns 202 + id)
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/projects \
     -d '{"name":"todo","prompt":"a simple todo app"}'
# 4. poll status
curl -s $H -H 'X-User-ID: <user-id>' localhost:9090/api/projects/<project-id>
# 5. approve when status = waiting_for_approval
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/projects/<project-id>/approve
```
`scripts/test-server.sh` (`make e2e`) chạy luồng kiểu này trên một server đã deploy.

### Các giá trị status

`pending -> generating -> waiting_for_approval -> deploying -> success | failed`
và `current_step`: `initializing, repo_created, tests_passed, merging, merged, building, testing, deploying`.

### Các chế độ chạy (quyết định bởi biến môi trường trong `main.go`)

| Chế độ | Điều kiện kích hoạt | Hành vi |
|---|---|---|
| repo-only | `REPO_ONLY=true` | Dừng sau khi repo GitHub được tạo |
| demo | `DEMO_TEMPLATE_REPO` được đặt | Clone một template thay vì gọi Claude, test giả lập, PR + merge, không deploy |
| deploy | `DEMO_TEMPLATE_REPO` + `GCP_PROJECT_ID` | Luồng demo cộng thêm deploy Cloud Run thật |
| default | không có | Sinh code thật bằng Claude + GCP integration riêng của user |

---

## 6. Database

Ba bảng được tạo bởi các migration goose trong `database/migrations/` (SQL có phiên bản, với `Up` và `Down`):

- `users` (id, name, email duy nhất, password_hash)
- `user_integrations` (user_id -> users, provider `github|gcp`, `encrypted_credentials`; duy nhất theo user+provider; `ON DELETE CASCADE`)
- `projects` (owner_id -> users, prompt, status, current_step, các URL repo/PR/live, error_message; index trên owner+status)

`serve` tự động chạy `MigrateUp` khi khởi động. Các cập nhật **compare-and-set** (`UpdateProjectIf(id, fromStatus, fields)`) được dùng để hai tác nhân (workflow và webhook) không thể ghi đè kết quả của nhau. Đây là cơ chế kiểm soát đồng thời (concurrency control) của dự án.

---

## 7. Makefile

### 7.1 Makefile là gì (và vì sao project này có nó)

`make` là một công cụ build kinh điển. **Makefile** là một file chứa các lệnh tắt có tên (**target**), mỗi target kèm các lệnh shell cần chạy. Trong project này nó không được dùng để biên dịch theo kiểu C. Nó là một **menu lệnh**: thay vì phải nhớ `go test -v -tags=integration ./...`, bạn chỉ cần gõ `make integration`.

Lợi ích nên nêu: một điểm vào chuẩn cho mọi developer, ít gõ sai, tự mô tả (`make help`), và mọi người dùng cùng một bộ lệnh.

Chạy `make help` để liệt kê tất cả. (Phần help được gõ tay trong file, nên nếu ai đó thêm target mà quên cập nhật thì help sẽ lỗi thời. Đây là một nhận xét review nhỏ nhưng hợp lý.)

### 7.2 Cú pháp bạn cần nhận ra

| Trong file | Ý nghĩa |
|---|---|
| `GO := go` | Một biến. Dùng dưới dạng `$(GO)`. Cho phép đổi binary Go (`make test GO=go1.26`). |
| `VERSION ?=` | `?=` nghĩa là "chỉ gán nếu chưa được truyền vào". Bạn truyền qua dòng lệnh: `make migrate-down VERSION=1793900001000`. |
| `.PHONY: build test ...` | Báo cho make biết các tên này là **lệnh, không phải file**. Nếu thiếu, một file tên `test` sẽ khiến `make test` báo "up to date" và không làm gì cả. |
| `@echo ...` | Dấu `@` ở đầu ẩn chính câu lệnh và chỉ in kết quả của nó. |
| `$$(...)` / `$${GOOS:-linux}` | `$$` là dấu `$` đã được escape, để shell (không phải make) nhìn thấy nó. `${GOOS:-linux}` = "dùng `GOOS` nếu có, nếu không thì dùng `linux`". |
| `\` ở cuối dòng | Nối lệnh sang dòng tiếp theo. |
| Dòng lệnh phải bắt đầu bằng **tab**, không phải dấu cách | Lỗi kinh điển của Makefile. |

### 7.3 Tất cả target, chia theo nhóm

**Build và dọn dẹp**

| Target | Chạy | Ghi chú |
|---|---|---|
| `make build` | `CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/anz-training .` | Cùng cờ build static binary như Dockerfile. `GOOS` mặc định là `linux`, hãy ghi đè cho laptop của bạn (`GOOS=darwin make build`). |
| `make clean` | xóa binary đã build, rồi xóa thư mục `bin/` rỗng | Phần xóa thư mục kết thúc bằng `|| true` để không bị lỗi nếu thư mục chưa rỗng. |
| `make deps` | `go mod download` rồi `go mod tidy` | Tải dependency và loại bỏ những cái không dùng khỏi `go.mod`/`go.sum`. |
| `make run` | `go run . serve` | Chạy API **và Temporal worker** ở máy local. Cần database và Temporal truy cập được, cùng file `.env`. |

**Chất lượng code**

| Target | Chạy | Ghi chú |
|---|---|---|
| `make fmt` | `gofmt -w` trên mọi file `.go` | **Ghi đè** file theo style chuẩn của Go. |
| `make fmt-check` | `gofmt -l`, báo lỗi nếu có file chưa được format | Chỉ kiểm tra (không sửa), dùng để chặn kiểu CI. |
| `make vet` | `go vet ./...` | Phân tích tĩnh để phát hiện code đáng ngờ. |

**Test** (chi tiết ở section 1)

| Target | Chạy | Ghi chú |
|---|---|---|
| `make test` | `go test -v -cover ./...` | Unit test + % coverage. |
| `make test-race` | `go test -race ./...` | Race detector (phát hiện race condition; chậm hơn, tìm lỗi concurrency). |
| `make integration` | `go test -v -tags=integration ./...` | **Cần Docker** (testcontainers khởi động MySQL). |
| `make test-all` | `test` rồi `integration` | Một target có thể phụ thuộc vào target khác; chúng chạy trước, theo thứ tự. |

**Database migration** (goose, qua binary của app)

| Target | Chạy |
|---|---|
| `make migrate-up` | `go run . migrate up` |
| `make migrate-status` | `go run . migrate status` |
| `make migrate-down VERSION=<n>` | `go run . migrate down-to <n>`. Từ chối chạy nếu thiếu `VERSION` (in cách dùng rồi thoát với lỗi). Chốt chặn này ngăn việc vô tình rollback toàn bộ. |

**Docker**

| Target | Chạy |
|---|---|
| `make docker-build` | `docker build -t anz-training .` |
| `make up` | `docker compose up --build` (MySQL + Temporal + app, chạy foreground) |
| `make down` | `docker compose down` (giữ lại volume) |
| `make logs` | `docker compose logs -f` |

**End to end (đầu-cuối)**

| Target | Chạy | Ghi chú |
|---|---|---|
| `make e2e` | `./scripts/test-server.sh` | Điều khiển một server **đã deploy**: tạo user, kết nối GitHub token, tạo và approve project, theo dõi deploy, lấy live URL. Cần `curl` và `jq`; đọc `PLATFORM_URL`, `API_KEY`, `GITHUB_TOKEN` từ file `scripts/test-server.env` (đã git-ignore). Nó tạo repo thật và deploy thật, nên không phải là unit test. |

### 7.4 Các quy trình điển hình cần biết mô tả

```bash
# first-time local setup, everything in Docker
# (there is no .env.example in this repo: create .env with DB_*, API_KEY, ENCRYPTION_MASTER_KEY)
make up                # then open http://localhost:8233 for Temporal, API on :9090

# develop without Docker for the app, but with DB + Temporal containers
docker compose up -d db temporal
make migrate-up && make run

# before opening a PR
make fmt && make vet && make test

# before merging something that touches the database
make test-all          # needs Docker
```

### 7.5 Những điều nên nói thẳng thắn nếu được hỏi

- **CI không dùng Makefile.** `.github/workflows/ci-cd.yml` gọi trực tiếp `go vet` và `go test`. Makefile dành cho developer; hai danh sách lệnh này có thể dần lệch nhau.
- **`make fmt-check` và `make test-race` không chạy trong CI.** Chỉ có `go vet`, unit test và integration test được chạy.
- `make test` dùng `-v` (verbose) nên output rất dài. Dùng `go test -cover ./...` để xem bảng tóm tắt.
- Thiếu `.env` sẽ hiện ra dưới dạng lỗi kết nối database, không phải lỗi của Makefile, vì chính app tự load `.env`.
- Không có `make lint` (không có `golangci-lint`) và không có target `make coverage`. Thêm một target `coverage` chạy `go test -coverprofile=coverage.out ./... && go tool cover -html=coverage.out` sẽ là một bổ sung nhanh và hữu ích.

---

## 8. Thuật ngữ: những từ nên dùng khi nói với manager

| Say this | Ý nghĩa |
|---|---|
| **Durable execution** | Một tiến trình sống sót qua sự cố (crash) vì tiến độ được lưu bền vững (Temporal). |
| **Orchestration** vs **choreography** | Một bộ điều phối kiểm soát các bước (workflow của chúng ta) so với các service tự phản ứng theo sự kiện của nhau. Chúng ta dùng orchestration. |
| **Idempotent** | Làm hai lần cho kết quả giống như làm một lần. Cần thiết vì việc retry luôn xảy ra. |
| **Deterministic workflow** | Code workflow được replay (chạy lại) cho ra kết quả giống hệt; bên trong không có đồng hồ/random/I/O. |
| **Replay** | Temporal dựng lại trạng thái workflow bằng cách chạy lại code dựa trên history đã ghi. |
| **At-least-once** execution | Một activity có thể chạy nhiều hơn một lần, nên nó phải idempotent. |
| **Compare-and-set (optimistic concurrency)** | Chỉ cập nhật nếu trạng thái hiện tại đúng như tôi mong đợi. Ngăn race condition. |
| **Human-in-the-loop (HITL)** | Một cổng trong workflow đòi hỏi quyết định của con người. |
| **Backoff / exponential backoff** | Chờ lâu hơn sau mỗi lần retry (2s, 4s, 8s...). |
| **Heartbeat** | Tác vụ dài báo rằng nó vẫn còn sống. |
| **Test double / fake / mock** | Một đối tượng thay thế dependency thật, dùng trong test. |
| **Table-driven tests** | Một thân test, nhiều bộ dữ liệu đầu vào. (Phong cách chuẩn của Go; repo này chỉ dùng nhẹ.) |
| **Unit vs integration test** | Unit: kiểm tra một phần riêng lẻ, chạy nhanh. Integration: các thành phần thật chạy cùng nhau (MySQL thật). |
| **Statement coverage** | % số câu lệnh (statement) trong code được test chạy qua. |
| **Race detector** | `go test -race`, tìm các truy cập bộ nhớ đồng thời không an toàn. |
| **Static analysis** | Kiểm tra code mà không chạy nó (`go vet`). |
| **Multi-stage build** | Kỹ thuật Docker để tạo image cuối cùng nhỏ gọn. |
| **Least privilege** | Mỗi tài khoản chỉ được cấp đúng quyền cần thiết (user non-root, runtime service account không có role). |
| **Secrets management** | Giữ bí mật ra khỏi code và image (Secret Manager). |
| **Encryption at rest** | Dữ liệu được mã hóa khi lưu trữ (AES-256-GCM trong MySQL). |
| **Authenticated encryption (AEAD)** | Mã hóa đồng thời phát hiện được việc bị sửa dữ liệu (GCM). |
| **HMAC** | Hash có khóa, chứng minh thông điệp đến từ người biết secret (webhook). |
| **Constant-time comparison** | So sánh secret mà không làm lộ thông tin qua thời gian xử lý. |
| **Workload Identity Federation (WIF)** | Xác thực không cần khóa từ GitHub sang Google Cloud bằng token OIDC có thời hạn ngắn. |
| **BYOK (bring your own key)** | Người dùng tự cung cấp Anthropic key của họ (lưu trong Secret Manager). |
| **Layered architecture** | Tách lớp handler -> service -> repository. |
| **Dependency injection** | Truyền dependency (qua interface) vào constructor, đây là điều giúp dùng được fake. |
| **Read model / source of truth** | MySQL là nơi API đọc dữ liệu; Temporal là engine thực thi. |
| **202 Accepted** | "Đã nhận, đang xử lý nền", câu trả lời đúng cho các tác vụ dài. |
| **CI/CD** | Tự động test/build (CI) và deploy (CD) sau mỗi thay đổi. |
| **Makefile / target / phony target** | Một file chứa các lệnh tắt có tên; target là một lệnh tắt; `.PHONY` đánh dấu nó là lệnh chứ không phải file. |
| **Observability** | Nhìn thấy hệ thống đang làm gì: log + Temporal history. (Chưa có metrics/tracing.) |

---

## 9. Các câu hỏi manager có thể hỏi (và câu trả lời ngắn)

**Vì sao dùng Temporal thay vì queue hoặc goroutine?**
Mỗi lần chạy kéo dài tới một giờ và có bước chờ con người approve tới 24 giờ. Temporal cung cấp khả năng sống sót khi restart, retry, timer và history nhìn thấy được mà không phải tự viết hạ tầng đó. Phiên bản trước làm mất các lần chạy khi restart.

**Chuyện gì xảy ra nếu server restart giữa chừng một project?**
Worker drain (hoàn tất việc đang làm) tối đa 30 giây; phần nào chưa xong sẽ được worker kế tiếp tiếp tục từ history. (Mục 6 trong checklist kiểm tra điều này bằng tay.)

**Bộ test đã đủ tốt chưa?**
Tốt cho handler, service, crypto và helper (75–96%), tổng thể 64,8%. Điểm yếu: phần nối dây trong `main`, chính hàm workflow của Temporal (chỉ có checklist thủ công), và code DB cần Docker. Bước tiếp theo: dùng `testsuite` của Temporal cho workflow.

**Secret có an toàn không?**
Credential được lưu bằng AES-256-GCM; secret production nằm trong Secret Manager; CI dùng WIF không cần khóa; Temporal history không chứa secret. Điểm yếu đã biết: một API key dùng chung với user ID truyền qua header, chưa có xoay vòng khóa (key rotation), `.env` nằm trong git history ban đầu.

**Đã sẵn sàng cho production chưa?**
Chưa hoàn toàn. Đường Temporal Cloud và việc deploy lên Cloud Run đã được viết và có unit test cho phần cấu hình, nhưng chưa được kiểm chứng với tài khoản thật (tài liệu cũng nói vậy). Chưa có xác thực người dùng thật, chưa có rate limiting, chưa có metrics.

**Làm sao xem vì sao một project thất bại?**
`GET /api/projects/{id}` -> `error_message`; Temporal UI -> workflow ID = project ID -> History; `docker compose logs app`.

**Bạn xử lý concurrency (đồng thời) như thế nào?** Workflow ID = project ID (chỉ một lần chạy đang mở), MySQL compare-and-set trên `status` (chỉ một bên thắng), webhook là bên duy nhất ghi kết quả cuối cùng, và việc generate bị giới hạn ở 2. Điểm yếu: một số lệnh ghi không có điều kiện, và việc tạo project chưa có idempotency key. Xem section 10.1.

**Có idempotent không?** Activity chạy theo at-least-once, nên mỗi activity hoặc là check-then-act hoặc ghi giá trị tuyệt đối; bước claim cố ý không retry; việc trigger deploy được cứu bởi concurrency group của GitHub. Không phải exactly-once, không có rollback. Xem section 10.2.

**WIF có thể hết hạn trước khi deploy không?** Không: pool/provider/binding không có hạn dùng và token được cấp lúc deploy. Nó chỉ hỏng nếu repo bị đổi tên hoặc cấu hình bị thay đổi. GitHub PAT mới là credential có thể hết hạn. Xem section 10.3.

**Vì sao redeploy là một workflow riêng?** Lúc đó workflow chính đã kết thúc; redeploy dùng lại cùng workflow ID và cùng code chờ deploy. Phương án thay thế là entity workflow. Xem section 10.4.

**Bạn sẽ làm gì tiếp theo?** (chọn hai hoặc ba)
1. Thêm test cho workflow bằng `go.temporal.io/sdk/testsuite`.
2. Xác thực thật thay cho `X-User-ID`; so sánh API key theo constant-time.
3. Đổi (rotate) thông tin DB bị lộ trong git history; thêm xoay vòng/đánh version khóa cho `ENCRYPTION_MASTER_KEY`.
4. Thêm ngưỡng coverage và báo cáo coverage vào CI.
5. Metrics và tracing (Temporal SDK hỗ trợ Prometheus/OpenTelemetry).
6. Thêm `workflow.GetVersion` và idempotency key cho `POST /api/projects`; làm cho `UpdateProject`/`MarkFailed` có điều kiện (section 10).

---

## 10. Đi sâu vào thiết kế kỹ thuật (concurrency, idempotency, WIF, redeploy)

Số dòng lấy từ nhánh `main` ngày 2026-12-02. Khi quản lý yêu cầu xem code, hãy mở file tại đúng dòng đó.

### 10.1 Concurrency (đồng thời): cái gì có thể xung đột (race) và cái gì ngăn chặn

Câu hỏi cần đặt ra cho mỗi trường hợp là "hai việc nào có thể xảy ra cùng lúc?"

| # | Race (xung đột) | Cái gì ngăn chặn | Ở đâu |
|---|---|---|---|
| 1 | Người dùng (hoặc client retry) khởi động **cùng một project hai lần** | Workflow ID = project ID. Temporal chỉ cho phép một run *đang mở* cho mỗi ID và trả lời "already started", code chuyển thành `ErrAlreadyRunning` (cần cờ `WorkflowExecutionErrorWhenAlreadyStarted`, nếu không SDK sẽ giấu lỗi này) | `service/temporal_runner.go:36` |
| 2 | Hai run **claim** (giành quyền sở hữu) cùng một project | Compare-and-set `pending -> generating`; `false` nghĩa là "người khác đang sở hữu" và workflow kết thúc êm lặng | `service/activities.go:110`, `service/project_workflow.go:126` |
| 3 | **Workflow và webhook** cùng ghi kết quả | Webhook là nơi duy nhất ghi status cuối cùng, bằng CAS từ `deploying`. Workflow chỉ *chờ* signal và không bao giờ ghi success. Webhook đến muộn hoặc bị gửi trùng sẽ được phát hiện (`cur.Status == p.Status` trả về `duplicate: true`) | `handler/webhook.go:127` và các dòng sau |
| 4 | Watchdog deploy (timer) kích hoạt **đúng lúc** kết quả thật đến | `FailDeploy` là CAS từ `deploying`, nên kết quả đã lưu không bao giờ bị ghi đè. Và chiều ngược lại: nếu timer thắng nhưng deploy sau đó thực sự thành công, webhook sẽ khôi phục (nhánh "truth wins", sự thật thắng) | `activities.go:274`, `handler/webhook.go` (`WatchdogFailurePrefix`) |
| 5 | Webhook đến **trước khi** project ở trạng thái `deploying` | Workflow đặt `status = deploying` **trước khi** gọi `MergePR`, nên khi deploy bắt đầu thì trạng thái đã đúng | `project_workflow.go:157` rồi `:163` |
| 6 | **Signal** của webhook **đến trước khi** workflow đọc nó | Temporal lưu signal trong history và giao khi channel được đọc, nên không mất signal nào | `waitForDeploy`, `project_workflow.go:232` |
| 7 | Hai request **redeploy** thủ công | Bước kiểm tra trước ở handler chỉ đọc; chốt chặn thật là CAS trong `ClaimRedeploy` cộng với quy tắc một-run-đang-mở-cho-mỗi-ID | `activities.go:236`, `temporal_runner.go:82` |
| 8 | Quá nhiều lần **generation** cùng lúc (nặng, tốn tiền) | Task queue riêng `anz-generate` với `MaxConcurrentActivityExecutionSize = 2`. Thay cho semaphore trong process trước đây | `service/temporal_worker.go:33` |
| 9 | Hai lần **deploy** của cùng một repo được sinh ra | Trong workflow của repo được sinh: `concurrency: group: deploy, cancel-in-progress: true` (run mới hủy run cũ) | `templates/deploy.yml.tmpl` |
| 10 | Hai lần **cập nhật IAM** cùng một GCP policy | `addBinding` là read-modify-write kèm retry (`tryAddBinding`, `retryableIAM`), và cờ "ready" được bảo vệ bằng mutex | `service/gcp.go:243`, `:266` |

**CAS hoạt động thế nào (hãy nói được câu này):** `UpdateProjectIf` chạy `UPDATE projects SET ... WHERE id = ? AND status = ?` và trả về `RowsAffected == 1`. Database thực hiện thao tác này một cách atomic, nên đúng một caller đồng thời thấy `true`. Đây là **optimistic concurrency** (đồng thời lạc quan): không giữ lock nào, bên thua chỉ nhận `false` và tự quyết định làm gì tiếp. Cột status đóng vai trò "version". Lưu ý comment trong code: *fields must change the status* (các field phải làm đổi status), vì MySQL đếm số dòng *bị thay đổi*, không phải số dòng khớp điều kiện. Các caller chỉ đổi `current_step` (sự kiện progress, bước merge) cố tình bỏ qua giá trị boolean.

**Bên trong một workflow không có concurrency nào để quản lý.** Code workflow chạy trên một thread và mang tính deterministic (xác định); `selector` là cách nó chờ "signal approve HOẶC timer" mà không cần goroutine hay lock (`awaitApproval`, `project_workflow.go:206`). Các project khác nhau chạy song song vì chúng là các workflow khác nhau, và chúng không chia sẻ gì ngoài dòng database của chính project đó.

**Những điểm yếu cần thừa nhận (hãy nói trước):**
- `UpdateProject` và `MarkFailed` là **ghi vô điều kiện** (ai ghi sau thì thắng). Hiện tại an toàn vì trong các giai đoạn đó workflow là bên duy nhất ghi project đó, nhưng đây là quy ước, không phải thứ database cưỡng chế.
- Không có transaction, row lock hay cột version. CAS trên `status` là cơ chế kiểm soát duy nhất. Mỗi lần ghi là một câu lệnh đơn, nên hiện chưa cần thêm.
- `POST /api/projects` **không có idempotency key**: client retry sẽ tạo project thứ hai. Ngoài ra handler insert dòng *rồi mới* khởi động workflow (`handler/project.go:105`). Nếu process chết giữa hai bước, dòng đó ở `pending` mãi mãi mà không có workflow. Trường hợp start thất bại đã được xử lý (status đặt thành `failed`), còn crash giữa chừng thì chưa.
- `service.yml` ghim một instance. Với nhiều instance, thiết kế vẫn đúng (Temporal chia task, DB dùng CAS), nhưng chưa được load test.

### 10.2 Idempotency: workflow, activity và các bước nhỏ bên trong

**Hai khái niệm khác nhau, đừng lẫn:**
- **Deterministic** (quy tắc cho *workflow*): replay cùng một history cho ra cùng các quyết định. Vì vậy workflow không có `time.Now`, không I/O, không random. Đây là thứ cho phép Temporal dựng lại state sau crash.
- **Idempotent** (quy tắc cho *activity*): chạy một bước hai lần có tác dụng giống chạy một lần. Cần thiết vì Temporal đảm bảo activity chạy **at-least-once** (ít nhất một lần): worker có thể làm xong việc rồi chết trước khi báo cáo, và bước đó sẽ chạy lại.

**Ở mức workflow**, một run không thể bắt đầu hai lần (mục 10.1 #1, #2). Đường xử lý lỗi của workflow cũng an toàn: `markFailed` chạy trong *disconnected context* để run bị cancel vẫn ghi được lỗi (`project_workflow.go:106`).

**Từng activity một** (đây là bảng cần nắm):

| Activity (`activities.go`) | Nếu chạy hai lần | Cách xử lý | Retry policy |
|---|---|---|---|
| `ClaimProject` `:110` | sẽ **sai** | CAS `pending -> generating`. Retry sau khi mất phản hồi sẽ thấy state đã đổi và báo sai "owned by another run" | **chỉ 1 lần thử** (`claimCtx`, `project_workflow.go:50`); lỗi được ghi là `failed` |
| `PrepareAndCreateRepo` `:119` | an toàn | *Kiểm tra rồi mới tạo* ở mọi bước: GCP pool/provider/service account được tra cứu trước khi tạo (`gcp.go:368`); IAM binding trả về "already bound" (`gcp.go:281`); `CreateRepo` gặp 422 thì tra repo và tiếp tục với nó (`github.go:303`; tên chứa project ID nên nếu tìm thấy thì là của mình); Actions variables dùng POST, gặp 409/422 thì PATCH (`github.go:347`); các file commit dùng `sha` của file đã tồn tại (`putFile`, `github.go:395`). Lần ghi DB cuối đặt giá trị tuyệt đối | light: 3 lần thử, backoff từ 2 s đến 30 s |
| `GenerateAndOpenPR` `:147` | an toàn, nhưng tốn tiền | Bắt đầu từ workspace sạch (`Cleanup` trước, `demo_generator.go:56`); `git push --force` lên một feature branch cố định (`github.go:554`); mở PR gặp 422 thì tìm và dùng lại PR đang mở (`github.go:579`); luôn `defer Cleanup` | **2 lần thử** (một lần để chịu được worker restart), timeout 60 phút, heartbeat |
| `UpdateProject` `:185` | an toàn | Ghi giá trị tuyệt đối (`status = X`), không bao giờ "tăng thêm" | light |
| `MergePR` `:191` | an toàn | Nếu GitHub trả 405/409 thì kiểm tra tiếp "đã merge chưa?"; nếu rồi thì tính là thành công (`github.go:615`). Bước `merged` được ghi bằng CAS | light |
| `WatchDeploy` `:216` (polling mode) | an toàn | Các lần ghi là CAS từ `deploying`, nên watch được khởi động lại sẽ chạy tiếp | 3 lần thử, heartbeat |
| `ClaimRedeploy` `:236` | sai khi retry | CAS, cùng lý do như claim | 1 lần thử |
| `TriggerDeploy` `:256` | **không hoàn toàn idempotent** | `workflow_dispatch` của GitHub không có cơ chế chống trùng: retry sau khi mất phản hồi có thể bắt đầu lần deploy thứ hai. Điều này vô hại nhờ `concurrency` group với `cancel-in-progress` của repo được sinh (run mới thắng), nên kết quả cuối là một lần deploy | light |
| `FailDeploy` `:274` | an toàn | CAS từ `deploying` | light |
| `MarkFailed` `:282` | an toàn | Đặt giá trị tuyệt đối | light |

**Các bước nhỏ bên trong một activity không atomic**, và thiết kế không giả vờ là có. `PrepareAndCreateRepo` thực hiện khoảng mười lời gọi tới GCP và GitHub; nếu process chết sau bước 6, Temporal chạy lại toàn bộ activity và các bước 1 đến 6 thấy việc của mình đã xong (mẫu check-then-act ở trên) rồi đi tiếp. Tính chất này gọi là **convergent** (hội tụ): lặp lại sẽ đưa bạn về cùng một trạng thái cuối. Không có rollback, không có saga, không có compensation (repo tạo dở được để lại rồi dùng lại khi retry; nếu project kết thúc `failed` thì repo vẫn còn).

**Các biện pháp an toàn khác:**
- Lỗi non-retryable (không retry): lỗi cấu hình (thiếu integration, key sai) được bọc bằng `NewNonRetryableApplicationError` (`activities.go:61`), nên Temporal không phí ba lần thử.
- Input của activity chỉ chứa ID và cờ, nên khi retry nó nạp lại state *hiện tại* từ MySQL và không bao giờ dùng bản cũ.
- Webhook cũng idempotent: các sự kiện "progress" lặp lại bị bỏ qua (`StepRank`: sự kiện chỉ đi tiến), và "result" trùng lặp trả về `duplicate: true` (`handler/webhook.go`).

**Những điểm yếu cần thừa nhận:**
- `MergePR` tính `mergeAt = time.Now() - skew` *bên trong* activity. Khi retry, nó muộn hơn thời điểm merge thật. Ở **polling mode**, `WatchDeploy` dùng nó như "tìm run được tạo sau thời điểm này", nên một retry quá muộn có thể bỏ lỡ run. Webhook mode không dùng giá trị này. Đây là trường hợp biên nhỏ, chưa có test.
- Việc `TriggerDeploy` dispatch hai lần (nêu trên) dựa vào một tính năng của GitHub, không phải code của mình.
- Không có `workflow.GetVersion`: sửa code workflow khi còn run đang mở (ví dụ một run đang chờ approval 24 giờ) có thể gây **lỗi non-determinism** khi replay. Với project training thì chấp nhận được; với production thì cần versioning. Đây cũng là một lý do nữa để làm workflow test suite (mục 1.3).
- Tính idempotent của cả chuỗi được kiểm chứng bằng unit test với fake cho từng activity và lời gọi GitHub (ví dụ các trường hợp 422), không phải bằng test tự động end-to-end kiểu "kill worker giữa chừng"; đó là mục checklist số 6 trong `docs/temporal.md` (làm thủ công).

### 10.3 WIF có thể hết hạn nếu thiết lập từ đầu không?

**Không, vì có ba thứ khác nhau đang bị nhầm lẫn:**

| Thứ | Thời gian sống | Được tạo khi nào | Có thể "hết hạn" không? |
|---|---|---|---|
| WIF **pool, provider, deployer service account, IAM binding** (`gcp.go:368`, `BindRepo`) | Cấu hình vĩnh viễn, **không có ngày hết hạn** | Một lần, trong `PrepareAndCreateRepo` (trước khi generation) | Không. Chỉ đổi khi có người hoặc script thay đổi |
| **OIDC token** của GitHub cho job | Vài phút | Đầu mỗi deploy job (`id-token: write`) | Có, nhưng mỗi run đều có token mới |
| **Access token** của Google mà job nhận được khi đổi | Khoảng 1 giờ theo mặc định | Đầu mỗi deploy job, bởi `google-github-actions/auth` | Có, nhưng cũng mới cho mỗi run, và deploy chỉ mất vài phút |

Vì vậy khoảng cách dài (generation, rồi tối đa 24 giờ chờ approval) không quan trọng: không có gì được cấp từ đầu mà dùng ở cuối. Đó cũng là lý do một **redeploy vài tuần sau** vẫn chạy mà không cần thiết lập lại.

**Cái gì có thể làm hỏng (đây là danh sách rủi ro thật):**
1. **Binding gắn với từng repo** (`attribute.repository/<owner>/<repo>`, `gcp.go:446`). Nếu repo bị **đổi tên hoặc chuyển giao**, binding không còn khớp và auth thất bại.
2. `GCP_ALLOWED_GITHUB_OWNERS` thay đổi: `EnsureBase` patch `attributeCondition` của provider (`gcp.go:401`), nên một owner bị bỏ khỏi danh sách sẽ ngừng hoạt động ở lần thiết lập base kế tiếp.
3. Ai đó xóa provider, pool, service account hoặc IAM role. Pool/provider bị xóa chỉ là soft-delete trong một khoảng thời gian, nhưng deploy vẫn thất bại trong lúc đó.
4. Thay đổi IAM cần một lúc ngắn để lan truyền. Đó là lý do `addBinding` có retry. Lần deploy đầu tiên diễn ra rất lâu sau đó, nên trên thực tế không thành vấn đề.
5. **Chỉ ở static mode**: `GCP_WIF_PROVIDER` / `GCP_SERVICE_ACCOUNT` được sao chép vào Actions variables của từng repo lúc tạo (`configureActions`, `github.go:334`). Nếu platform đổi provider về sau, **các repo cũ vẫn giữ giá trị cũ** cho đến khi được cập nhật.

**Credential thật sự có thể hết hạn là GitHub token (PAT) của người dùng.** Nó được lưu mã hóa và được `MergePR` dùng, mà `MergePR` chạy *sau* thời gian chờ approval. Một fine-grained token hết hạn trong lúc chờ sẽ làm merge thất bại với lỗi 401 (project chuyển sang `failed` kèm thông báo lỗi). Biện pháp giảm thiểu hiện tại: mỗi activity nạp token mới nhất, nên nếu người dùng cập nhật token qua `/api/integrations/github` trong lúc chờ rồi activity retry, nó sẽ dùng token mới. Việc này không tự động.

**Cách thất bại:** WIF hỏng sẽ hiện ra là một **deploy job thất bại** trong repo được sinh; webhook khi đó báo `failed` với "Deployment failed at the setup stage" (`deploy.yml.tmpl`, nhánh failure), vì auth là bước đầu tiên trước build. Không có bước kiểm tra trước (pre-flight) WIF trước khi merge.

### 10.4 Tại sao redeploy là một workflow riêng?

**Sự thật từ code:**
- `ProjectWorkflow` kết thúc (Completed hoặc Failed) khi biết kết quả deploy (`project_workflow.go:170-173`). Redeploy chỉ được phép từ `success`, hoặc từ `failed` *sau khi* đã merge (`StepRank >= merged`, `activities.go:244`). Vì vậy **tại thời điểm đó workflow chính không còn tồn tại như một workflow đang chạy.**
- `RedeployWorkflow` (`project_workflow.go:179`) ngắn gọn: claim, trigger, chờ. Nó bắt đầu với **cùng workflow ID** = project ID (`temporal_runner.go:98`), điều này hợp lệ vì run trước đã đóng (design spec nói rõ: "same workflow ID, started after the previous run finished, so ID reuse is allowed").
- Nó **tái sử dụng các thành phần chung**: `waitForDeploy`, `watchCtx`, mẫu claim/markFailed, và cùng một webhook. Webhook gọi `SignalWorkflow(projectID)` và không quan tâm loại workflow nào đang chạy.

**Tại sao không giữ nó trong workflow chính?** Để gộp vào, workflow chính phải **mở mãi mãi sau khi success**, chờ một signal redeploy có thể đến. Vấn đề:
1. **Vòng đời và history không có giới hạn.** History của Temporal có giới hạn kích thước; workflow lặp trong nhiều tháng cần `continue-as-new`. Thêm phức tạp cho một hành động hiếm.
2. **Nó còn phải bao phủ các project `failed`.** Sau một lần deploy thất bại, workflow chính đã kết thúc; redeploy một project failed vẫn phải hoạt động, nên dù sao cũng cần thêm một đường start thứ hai.
3. **Mục tiêu khác nhau.** Workflow chính trả lời "build app này". Redeploy trả lời "chạy lại deploy hiện có". Workflow riêng dễ đọc, dễ test và dễ xem trên UI hơn (mỗi run có history ngắn riêng).
4. **Mỗi project đang chạy sẽ giữ state của một worker slot** (timer, signal) cho mọi project từng được tạo.

**Cái giá phải trả:**
- Hai đường code phải giữ đồng bộ (claim, `markFailed`, nhánh polling với signal bị viết hai lần). Phần dùng chung chỉ là `waitForDeploy`.
- Trên UI, tìm theo project ID sẽ thấy **nhiều run dưới một ID** (run đầu tiên, rồi mỗi lần redeploy). Điều này là bình thường: hãy mở run mới nhất.
- Nó dựa vào *workflow ID reuse policy* mặc định của Temporal (cho phép dùng lại khi run trước đã đóng). Code không đặt chính sách này một cách tường minh, nên cần ghi chú trong comment hoặc cố ý đặt `ALLOW_DUPLICATE`.

**Phương án thay thế (hãy nói là bạn đã cân nhắc):** một **"entity workflow"** sống lâu cho mỗi project: một workflow ID cho cả vòng đời project, nhận signal (`approve`, `redeploy`) trong một vòng lặp, với `continue-as-new`. Đó là mô hình sạch hơn nếu sau này thêm redeploy, rollback, delete và các hành động tương tự, và history trên UI sẽ nằm ở một chỗ. Với chỉ một hành động thêm, workflow thứ hai đơn giản hơn. Nếu quản lý muốn "mọi thứ ở một chỗ", đây là bước tiếp theo, và nó cũng đi cùng với việc thêm `workflow.GetVersion`.

### 10.5 Các ví dụ thực tế từ project này (dùng khi bạn giải thích)

Đây là các câu chuyện cụ thể dùng đúng tên thật trong code. Mỗi ví dụ kết thúc bằng một test bạn có thể chạy để chứng minh (`go test ./service/ -run <name> -v`).

**Ví dụ A: hai request cùng claim một project (concurrency, CAS)**

```
project p1, status = pending
request 1: ClaimProject -> UPDATE ... WHERE id='p1' AND status='pending'  -> 1 row changed -> true  (status = generating)
request 2: ClaimProject -> UPDATE ... WHERE id='p1' AND status='pending'  -> 0 rows changed -> false (workflow kết thúc êm lặng)
```
Chỉ database quyết định ai thắng; không có lock nào trong Go. Chứng minh: `TestActivities_ClaimProject_OnlyOnce` (`service/activities_test.go:55`): lần claim đầu trả về `true`, lần thứ hai trả về `false`.

**Ví dụ B: người dùng bấm đúp "Create" hoặc "Approve"**
- Tạo hai lần với cùng project ID là không thể từ API (mỗi POST tạo một ID mới), nhưng `Start` lần thứ hai cho *cùng* ID sẽ nhận `WorkflowExecutionAlreadyStarted`, runner chuyển thành `ErrAlreadyRunning` (HTTP 409 khi redeploy). Chứng minh: `TestRunner_Start_AlreadyStartedMapsToErrAlreadyRunning` (`service/temporal_runner_test.go:88`).
- Approve hai lần: lần gọi thứ hai gửi thêm một signal mà workflow bỏ qua, nên vô hại. Chứng minh: `TestRunner_Approve_Twice_IsHarmless` (`:126`). Nếu run đã kết thúc (ví dụ timer 24 giờ đã kích hoạt), runner trả về `ErrNoPendingRun` và API trả 409 "this run is no longer active; create the project again".

**Ví dụ C: worker chết giữa chừng `PrepareAndCreateRepo` (activity retry)**

```
attempt 1: EnsureBase ok -> BindRepo ok -> CreateRepo ok (repo my-app-1234abcd đã tồn tại)
           -> configureActions: ghi được 3 trên 5 variables -> worker crash
attempt 2 (Temporal retry toàn bộ activity):
           EnsureBase: mọi thứ đã có, 0 thay đổi          (gcp.go:368, "exists before create")
           BindRepo:   binding đã có -> "already bound"   (gcp.go:281)
           CreateRepo: GitHub trả 422 "name exists" -> GET repo -> tiếp tục (github.go:303)
           variables:  POST trả 409/422 -> PATCH để cập nhật (github.go:347)
           files:      PUT 422 -> GET sha của file -> PUT lại kèm sha (github.go:395)
           -> trạng thái cuối giống như chưa từng có crash
```
Chứng minh: `TestGitHub_CreateRepo_RepeatAfterPartialSuccess` (`service/github_test.go:773`) đặt tình huống "repo, variables và files đã tồn tại" và kiểm tra variables được PATCH và file được PUT lại kèm sha; `TestGCP_EnsureBase_Idempotent` (`service/gcp_test.go:288`) chạy setup hai lần và khẳng định lần chạy thứ hai thực hiện **không** thay đổi nào. Chốt chặn chống bỏ qua lỗi quá dễ dãi: `TestGitHub_CreateRepo_OtherCreateErrorStillFails` (`:794`): lỗi 422 mà *không phải* "name exists" (ví dụ vượt quota) vẫn thất bại.

**Ví dụ D: deploy chậm, watchdog kích hoạt, rồi deploy thực sự thành công (race giữa timer và webhook)**

```
t=0     merge xong, status = deploying, workflow chờ (timer = DEPLOY_TIMEOUT, giả sử 15 phút)
t=15m   15 phút không có webhook -> FailDeploy: CAS deploying -> failed,
        error_message = "<WatchdogFailurePrefix> for 15m0s"          (activities.go:274)
t=17m   deploy xong, GitHub Actions gọi webhook: status=success
        webhook thấy status=failed VÀ message bắt đầu bằng watchdog prefix
        -> "the truth wins": CAS failed -> success, xóa lỗi           (handler/webhook.go)
```
Và trường hợp ngược lại: nếu project thất bại vì một lý do **thật** ("Deployment failed at the build stage"), một webhook `success` đến sau sẽ bị từ chối với 409. Chứng minh: `TestWebhook_SuccessRecoversWatchdogFailure` (`handler/webhook_test.go:249`) và `TestWebhook_SuccessDoesNotOverrideRealFailure` (`:260`). Và độ an toàn của chính timer: `TestActivities_FailDeploy_DoesNotOverwriteTerminalStatus` (`service/activities_test.go:310`): `FailDeploy` trên project đã `success` không thay đổi gì.

**Ví dụ E: cùng một webhook được gửi hai lần (GitHub retry, `curl --retry 3` trong workflow)**
Lần gửi thứ hai: CAS từ `deploying` thay đổi 0 dòng, handler nạp project, thấy `cur.Status == p.Status`, và trả lời `200 {"duplicate": true}`; nó cũng gửi lại signal (vô hại, và bù cho trường hợp signal đầu bị mất). Chứng minh: `TestWebhook_DuplicateDelivery_StillOKAndSignalIsHarmless` (`handler/webhook_test.go:332`). Các sự kiện progress đến muộn hoặc sai thứ tự bị `StepRank` bỏ qua: `TestWebhook_ProgressNeverBackwards` (`:194`).

**Ví dụ F: timeline WIF cho một project (tại sao không có gì "hết hạn")**

```
Thứ Hai 10:00  POST /api/projects            -> PrepareAndCreateRepo: pool/provider/SA đã có; binding cho acme/my-app-1234abcd được tạo
Thứ Hai 10:20  PR được mở, status = waiting_for_approval
Thứ Ba  09:00  người dùng approve (23 giờ sau) -> MergePR -> GitHub Actions bắt đầu deploy job
Thứ Ba  09:01  job xin GitHub một OIDC token MỚI -> google-github-actions/auth đổi nó -> nhận Google token MỚI (~1 giờ)
Thứ Ba  09:04  deploy xong
Tháng sau      POST /api/projects/{id}/deploy -> RedeployWorkflow -> job nhận thêm một token MỚI; binding từ thứ Hai vẫn còn hiệu lực
```
Cái gì làm hỏng: lúc 08:59 thứ Ba có người đổi tên repo thành `acme/my-app` -> binding cho `acme/my-app-1234abcd` không còn khớp -> job thất bại ở bước auth -> webhook báo `failed` ("Deployment failed at the setup stage"). Cái gì khác cũng làm hỏng: GitHub token của người dùng hết hạn lúc 18:00 thứ Hai -> `MergePR` thất bại lúc 09:00 thứ Ba với lỗi 401 và project chuyển sang `failed` trước cả khi deploy bắt đầu.

**Ví dụ G: tại sao redeploy không nằm trong workflow chính (timeline các run dưới một ID)**

```
Workflow ID = project p1
 run 1  ProjectWorkflow    Thứ Hai 10:00 -> Thứ Ba 09:04   Completed  (status = success)      <- kết thúc ở đây
 run 2  RedeployWorkflow   Tháng sau 14:00 -> 14:03        Completed  (claim, trigger, chờ)
 run 3  RedeployWorkflow   (một lần redeploy thất bại sau đó)  Failed hoặc Completed
```
Nếu redeploy nằm trong run 1, run 1 sẽ phải mở suốt một tháng để chờ, và một project **failed** sau khi merge (run 1 đã Failed) vẫn cần một cách để khởi động lại. Hãy thử: sau khi một project kết thúc, `docker compose exec temporal temporal workflow list --address localhost:7233` hiển thị từng run với cùng Workflow ID. Chứng minh cho các chốt chặn: `TestRunner_Redeploy_Refusals` (`service/temporal_runner_test.go:139`) và `TestActivities_ClaimRedeploy_Refusals` (`service/activities_test.go:270`); phần start: `TestRunner_Redeploy_StartsRedeployWorkflow_AlreadyStartedIsErrAlreadyRunning` (`:168`).

**Tự thử trong demo (5 phút, cho thấy concurrency + idempotency trực tiếp):**
```bash
make up
# tạo một project (mục 5), rồi trong lúc nó đang waiting_for_approval:
curl -s $H -H 'X-User-ID: <id>' -X POST localhost:9090/api/projects/<pid>/approve   # 202
curl -s $H -H 'X-User-ID: <id>' -X POST localhost:9090/api/projects/<pid>/approve   # thường là 409 khi workflow đã chuyển sang deploying (status guard); nếu bạn bấm rất nhanh thì là 202 và signal thừa bị bỏ qua
# mở http://localhost:8233 -> workflow ID = <pid> -> History: một SignalReceived "approve", một timer bị hủy
# kill app giữa lúc generation:  docker compose kill app && docker compose up -d app
# History hiển thị ActivityTaskTimedOut / attempt 2 được retry, và project vẫn đạt waiting_for_approval
```

---

## 11. Tài liệu đọc thêm trong repo này

- `docs/temporal.md`: hướng dẫn chạy + checklist thủ công 8 mục cho workflow
- `docs/temporal-cloud.md`: thiết lập Temporal Cloud và thứ tự triển khai
- `docs/deploy-setup.md`: thiết lập GCP / Cloud Run
- `docs/superpowers/specs/*.md`: các tài liệu thiết kế (tại sao mọi thứ được xây như vậy)
- `docs/superpowers/plans/*.md`: các kế hoạch triển khai
- `Makefile`: `make help` liệt kê mọi lệnh
