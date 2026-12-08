# Kịch bản demo 10 phút: Go + Temporal + Unit Test + Thiết kế kỹ thuật

**Mục tiêu:** cho thấy mình đã học và dùng được các kỹ năng sẵn sàng cho công việc thật. Business logic (AI App Builder) chỉ là "bối cảnh", không phải trọng tâm. Trọng tâm: **unit test, Temporal, concurrency, security**.

**Thông điệp xuyên suốt (nói ở đầu và cuối):**
> "Mình không tập trung vào sản phẩm. Mình dùng project này để thực hành những thứ cần cho công việc thật: test có chiến lược, workflow bền vững với Temporal, và thiết kế an toàn khi chạy đồng thời."

---

## Chuẩn bị trước (5 phút, làm trước giờ demo)

```bash
make up                       # mysql + temporal + app (đợi healthy)
# mở sẵn các tab:
#   1. Terminal (đã cd vào repo)         2. Editor mở sẵn các file bên dưới
#   3. Temporal UI  http://localhost:8233   4. Postman: import docs/demo/anz-demo.postman_collection.json
```
- Postman: điền biến `apiKey` (=`API_KEY` trong `.env`) và `githubToken`. Chạy trước request **1. Create user** và **2. Connect GitHub token** để có `userId`. Chuẩn bị sẵn biến shell cho phần curl: `export H='-H x-api-key:<API_KEY>'`, `export U=<userId>`, `export P=<projectId>`.
- Chạy thử `go test ./...` một lần để cache build (demo sẽ nhanh).
- Mở sẵn trong editor: `service/project_workflow.go`, `service/activities.go`, `repository/store.go`, `crypto/aes_test.go`, `service/activities_test.go`, `handler/webhook_test.go`.
- **Phương án dự phòng:** nếu không có GitHub token/mạng, vẫn demo được: tạo project sẽ fail ở bước tạo repo, và Temporal UI hiển thị **retry + lỗi + error_message**. Đó cũng là một demo tốt cho "retry policy". Phần test và code không phụ thuộc mạng.

---

## Phút 0:00 – 0:45 | Mở đầu và bản đồ (45 giây)

**Nói:** "Project là backend Go nhận một prompt rồi chạy một quy trình dài: tạo repo, sinh code, chờ người duyệt, merge, deploy. Quy trình kéo dài từ vài phút đến 24 giờ nên mình dùng Temporal. Mình sẽ demo 3 phần: unit test, Temporal, và thiết kế concurrency + security."

**Chỉ vào sơ đồ lớp** (1 câu): `handler -> service -> repository -> database`. "Handler không đụng SQL, repository không biết HTTP. Nhờ tách lớp và dùng interface nên mình test từng lớp độc lập được."

---

## Phút 0:45 – 3:15 | PHẦN 1: Unit test (2 phút 30 giây)

**Ý chính cần truyền đạt:** chiến lược test, không phải con số coverage.

### 1) Chạy test và coverage (30 giây)
```bash
go test -cover ./...
```
**Nói:** "Chỉ dùng thư viện chuẩn: `testing` và `net/http/httptest`. 35 file test, 159 test function, tổng coverage khoảng 65% khi không có Docker. Handler 80%, service 75%, crypto 91%, helper 96%. Mình biết rõ phần yếu: repository chỉ được test bằng integration test (cần Docker)."

### 2) Fake thay vì mock (60 giây)
Mở `service/activities_test.go:55` `TestActivities_ClaimProject_OnlyOnce`.
```bash
go test ./service/ -run TestActivities_ClaimProject_OnlyOnce -v
```
**Nói:** "Mình dùng **fake viết tay** (`internal/testutil/memstore.go`) thay vì mock library. Fake này cài đặt đúng compare-and-set như database thật, nên test chứng minh được hành vi: lần claim thứ nhất `true`, lần thứ hai `false`. Mock chỉ phát lại câu trả lời mình tự kịch bản hóa."
Chỉ nhanh dòng `var _ handler.ProjectStore = (*repository.Store)(nil)`: "kiểm tra lúc compile để fake không lệch khỏi implementation thật".

### 3) Test các tình huống lỗi thật (45 giây)
```bash
go test ./service/ -run 'RepeatAfterPartialSuccess|EnsureBase_Idempotent' -v
go test ./handler/ -run 'Webhook_(DuplicateDelivery|SuccessDoesNotOverrideRealFailure|SuccessRecoversWatchdogFailure)' -v
```
**Nói:** "Mình test các ca khó: chạy lại sau khi crash giữa chừng, webhook gửi trùng, kết quả đến muộn sau khi watchdog đã fail. Đây là loại bug chỉ xuất hiện ở production."
Nhắc thêm 2 điểm kỹ thuật: external test package (`package handler_test`) để test như người gọi thật, và build tag `integration` + testcontainers cho MySQL thật. `go test -race` để phát hiện data race.

**Điểm trung thực (nói ngắn):** "Workflow Temporal chưa có test tự động. Bước tiếp theo là dùng `go.temporal.io/sdk/testsuite`."

---

## Phút 3:15 – 6:15 | PHẦN 2: Triển khai Temporal (3 phút)

### 1) Code: workflow vs activity (60 giây)
Mở `service/project_workflow.go:116` `ProjectWorkflow`, cuộn từ trên xuống.
**Nói:** "Workflow là kế hoạch, activity là việc thật. Workflow phải **deterministic**: không `time.Now`, không I/O, nên mọi side effect nằm trong activity (`service/activities.go`). Nhờ vậy Temporal replay lại history được sau khi crash."
Chỉ 3 điểm:
- `:206` `awaitApproval`: dùng `selector` chờ **signal `approve` hoặc timer 24h** (human-in-the-loop), không cần goroutine hay lock.
- `:38`, `:50`, `:59`: **retry policy khác nhau theo loại bước**: bước nhẹ 3 lần backoff, bước claim **chỉ 1 lần** (giải thích ở phần concurrency), generate 60 phút + heartbeat.
- `service/temporal_worker.go:33`: hai task queue, queue `anz-generate` giới hạn **2 job đồng thời**.

### 2) Chạy thật trên Temporal UI + Postman (90 giây)
Postman (collection chỉ có happy path, 6 request):
1. Request **3. Create project** -> 202. Chuyển sang Temporal UI (http://localhost:8233), tìm **Workflow ID = project ID**.
2. Mở tab **History**: chỉ `ActivityTaskScheduled/Completed` từng bước, rồi **timer đang chờ** ở bước approval.
3. Request **4. Get project status** -> `waiting_for_approval`. **Nói:** "API đọc MySQL (read model), Temporal là execution engine."
4. Request **5. Approve** -> 202. Quay lại UI: thấy `WorkflowExecutionSignaled`, timer bị hủy, workflow đi tiếp.

### 3) Độ bền: kill worker giữa chừng (30 giây)
```bash
docker compose kill app && docker compose up -d app
```
**Nói:** "Worker nằm trong app. Mình kill app giữa chừng. Khi app lên lại, Temporal replay history và chạy tiếp đúng chỗ dở, không mất run. Trước đây dùng goroutine thì mất hẳn."
(Nếu dùng phương án dự phòng không có GitHub: chỉ vào **Pending Activities, attempt 2/3** và lỗi ở UI.)

---

## Phút 6:15 – 8:45 | PHẦN 3: Thiết kế kỹ thuật: Concurrency và Security (2 phút 30 giây)

### Concurrency (75 giây)
Mở `repository/store.go:118` `UpdateProjectIf`.
**Nói:** "Điểm mấu chốt: **compare-and-set** trên `status`: `UPDATE ... WHERE id=? AND status=?`, kiểm tra `RowsAffected == 1`. Database quyết định ai thắng, không cần lock trong Go. Đây là optimistic concurrency."

Bốn lớp bảo vệ (đọc nhanh, mỗi lớp 1 câu):
1. **Workflow ID = project ID** -> Temporal chỉ cho 1 run đang mở mỗi project (`service/temporal_runner.go:36`).
2. **CAS ở MySQL** -> hai bên (workflow và webhook) không ghi đè nhau.
3. **Webhook là nơi duy nhất ghi kết quả cuối**, workflow chỉ chờ signal; signal được Temporal lưu nên không mất dù đến sớm.
4. **Giới hạn worker** -> sinh code tối đa 2 job một lúc.

Demo bằng terminal (Postman chỉ có happy path): gọi approve lần 2 ngay sau lần 1:
```bash
curl -s -o /dev/null -w '%{http_code}\n' $H -H "X-User-ID: $U" -X POST localhost:9090/api/projects/$P/approve   # thường 409 (status guard); rất nhanh thì 202, signal thừa bị bỏ qua
```
Hoặc chạy `go test ./service/ -run ClaimProject_OnlyOnce -v` để thấy claim lần hai trả `false`.
**Nói thêm (idempotency, 20 giây):** "Temporal chạy activity *at-least-once* nên mọi activity phải an toàn khi chạy lại: tạo repo mà gặp 422 thì tra cứu repo cũ và đi tiếp, merge mà 'đã merge' thì coi là thành công, push dùng `--force` lên branch cố định. Riêng bước claim mình **cố tình không retry**." Có thể mở bảng ở `docs/PROJECT_GUIDE.md` mục 10.2.

### Security (75 giây)
Chạy nhanh bằng curl trong terminal (không cần Postman):
```bash
curl -s -o /dev/null -w '%{http_code}\n' localhost:9090/api/projects/$P                                   # không có API key -> 401
curl -s -o /dev/null -w '%{http_code}\n' $H localhost:9090/api/projects/$P                                # thiếu X-User-ID -> 401
curl -s -o /dev/null -w '%{http_code}\n' $H -H 'X-User-ID: other' localhost:9090/api/projects/$P          # user khác -> 404
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-Webhook-Secret: bad' -X POST localhost:9090/api/webhooks/github -d '{}'  # sai secret -> 401 (404 nếu webhook không bật)
```
Ý nghĩa từng dòng:
- Không có / sai API key -> **401**. Thiếu `X-User-ID` -> **401**.
- User B xem project của A -> **404 (không phải 403)**: "không tiết lộ ID có tồn tại".
- Webhook sai secret -> **401**: "xác thực trước khi đụng database; so sánh **constant-time**; secret của mỗi project là `HMAC-SHA256(rootSecret, projectID)`, nên secret nằm trong repo của user chỉ dùng được cho đúng project đó."
- `live_url` kiểu `javascript:` bị từ chối: chống XSS qua link.

Mở nhanh `crypto/aes_test.go:14` và `:37`: "Credential của user mã hóa **AES-256-GCM**, mỗi lần dùng nonce ngẫu nhiên; sai key hoặc dữ liệu bị sửa thì giải mã **thất bại** chứ không trả rác. Trường mã hóa gắn `json:"-"` nên không thể lộ qua API. Activity chỉ nhận ID, nên **không có secret trong Temporal history**."
Một câu về hạ tầng: "CI deploy bằng **Workload Identity Federation**: token ngắn hạn, không có file key; container chạy **non-root**; `.env` không vào image."

---

## Phút 8:45 – 10:00 | Kết: điểm yếu đã biết và bước tiếp theo (75 giây)

**Nói (thể hiện tư duy kỹ sư, không giấu điểm yếu):**
- "Mình biết các khoảng trống: danh tính đang là header `X-User-ID` với một API key dùng chung (chưa có auth thật); chưa có rate limiting; một số hàm ghi (`UpdateProject`, `MarkFailed`) không có điều kiện; `POST /api/projects` chưa có idempotency key; workflow chưa có test tự động và chưa dùng `workflow.GetVersion` để thay đổi code an toàn."
- "Bước tiếp theo mình sẽ làm: (1) test workflow bằng `testsuite`, (2) auth thật thay `X-User-ID`, (3) idempotency key và thêm versioning cho workflow."

**Câu chốt:** "Qua project này mình thực hành được: viết test có chiến lược với fake và httptest, thiết kế workflow bền vững với Temporal, và suy nghĩ về concurrency và security một cách có hệ thống. Mình sẵn sàng áp dụng vào công việc thật."

---

## Bảng tóm tắt thời gian

| Thời gian | Nội dung | Công cụ |
|---|---|---|
| 0:00 – 0:45 | Mở đầu, kiến trúc lớp | Editor |
| 0:45 – 3:15 | Unit test: coverage, fake vs mock, ca lỗi khó | Terminal |
| 3:15 – 6:15 | Temporal: code, UI, signal, kill worker | Editor, Temporal UI, Postman |
| 6:15 – 8:45 | Concurrency (CAS, workflow ID, idempotency) và Security | Editor, Terminal (curl) |
| 8:45 – 10:00 | Điểm yếu đã biết, bước tiếp theo, câu chốt | Nói |

## Câu hỏi có thể gặp (trả lời 1 câu, chi tiết ở `docs/PROJECT_GUIDE.md`)

| Câu hỏi | Trả lời ngắn | Mục |
|---|---|---|
| Vì sao không dùng mock library? | Interface nhỏ, hành vi quan trọng có trạng thái (CAS, "đã tồn tại" khi retry), fake viết tay kiểm chứng được hành vi thật | hội thoại / mục 1.2 |
| Workflow có idempotent không? | Workflow deterministic; activity at-least-once nên mỗi activity check-then-act hoặc ghi giá trị tuyệt đối; claim không retry | 10.2 |
| WIF có hết hạn trước khi deploy không? | Không: pool/provider/binding không hết hạn, token được cấp mới lúc deploy. Thứ có thể hết hạn là GitHub PAT | 10.3 |
| Vì sao redeploy là workflow riêng? | Workflow chính đã kết thúc; dùng lại cùng workflow ID và `waitForDeploy` | 10.4 |
| Coverage bao nhiêu? | 64.8% khi không có Docker; phần repository cần integration test | 1.3 |

## Danh sách kiểm tra trước khi bấm Start
- [ ] `make up` xong, app trả lời ở `:9090`, Temporal UI mở được ở `:8233`
- [ ] Postman: đã import collection, điền `apiKey`, `githubToken`, đã chạy request 1 và 2, đã `export H U P` cho curl
- [ ] `go test ./...` đã chạy một lần (cache)
- [ ] Các file trong editor đã mở sẵn, font đủ lớn
- [ ] Tắt thông báo; có phương án dự phòng nếu mạng/GitHub lỗi
- [ ] Đừng để lộ `.env`, `githubToken`, `API_KEY` trên màn hình chia sẻ
