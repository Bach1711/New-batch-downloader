# SPEC TÍNH NĂNG: Ghép Shorts (Batch Shorts Merger)

- **Dự án:** `MASYS Video Downloader` (`D:\Vibecode\MASYS-VIDEO-DOWNLOADER\New-batch-downloader`)
- **Tham chiếu giao diện (Mockup đã chốt):** `docs/mockup/index.html` (`D:\Vibecode\MASYS-VIDEO-DOWNLOADER\New-batch-downloader\docs\mockup\index.html`)
- **Nguyên tắc tích hợp bắt buộc:** **Zero-Touch** — tuyệt đối **không chỉnh sửa** mã nguồn và giao diện của chức năng Tải Video hiện có (`app.go`, `frontend/src/App.tsx`).

> **QUY TẮC BẮT BUỘC KHI CODE (ĐỌC KỸ TRƯỚC KHI LÀM):**
> 1. File `docs/mockup/index.html` **chỉ dùng làm tham chiếu cấu trúc, bố cục, nút bấm và luồng tương tác cho Tab mới (`Ghép Shorts 1.1x`)**.
> 2. **KHÔNG ĐƯỢC thay đổi hay làm mất giao diện cũ của tool** (`Tải Video`). Tuyệt đối không sửa `app.go`, `frontend/src/App.tsx`, hay làm hỏng CSS chung trong `frontend/src/style.css`.
> 3. Giao diện Tab mới (`Ghép Shorts 1.1x`) phải **bám theo phong cách/màu sắc của tool cũ** (dùng Tailwind CSS sẵn có trong `frontend/`) và giữ đúng cấu trúc/luồng thao tác như `docs/mockup/index.html`. Chỉ bọc ngoài bằng `AppShell.tsx` với thanh chuyển 2 tab gọn nhẹ.

---

## 1. Vấn đề là gì?
Người dùng vận hành nhiều kênh tổng hợp video ngắn (YouTube Shorts, TikTok, Reels) có sẵn hàng trăm đến hàng nghìn clip ngắn (`10s – 55s`) sau khi tải về từ tool `MASYS Video Downloader`.

Nếu thực hiện ghép thủ công bằng CapCut / Premiere sẽ gặp 4 nút thắt:
1. **Lặp lại tốn thời gian:** Kéo thủ công từng nhóm 5 clip, cộng nhẩm thời lượng sao cho `≥ 1 phút`, chỉnh speed `1.1x`, xuất từng file, lặp lại hàng trăm lần mỗi kênh.
2. **Dễ trùng hoặc bỏ sót clip gốc:** Với 500–700 file tiếng Nhật/Việt, rất dễ dùng trùng clip cũ hoặc sót clip chưa ghép.
3. **Lỗi kỹ thuật khi ghép hàng loạt:** Video tải về khác độ phân giải (`720×1280`, `1080×1920`, `2160×3840`), khác codec (`AV1`, `VP9`, `H.264`), khác FPS (`25`, `29.97`, `30`, `50`), lẫn file tải dở (`.part`, `.csv`, `.txt`), clip không có âm thanh, hoặc tên file chứa ký tự đặc biệt (`＂`, `#`).
4. **Dễ gián đoạn khi chạy lâu:** Quá trình xuất hàng trăm video có thể bị treo GPU encoder hoặc người dùng cần dừng giữa chừng — nếu không lưu tiến độ theo từng video và không có cơ chế tự khôi phục sẽ mất thời gian chạy lại.

---

## 2. Chân dung người dùng
- **Đối tượng:** Chủ kênh YouTube/TikTok/Reels tổng hợp (thể thao, highlight, giải trí) quản lý đồng thời nhiều thư mục kênh (5–20+ kênh).
- **Trình độ kỹ thuật:** Người dùng phổ thông, không muốn gõ lệnh CLI; cần thao tác chọn thư mục trực quan bằng cửa sổ Windows quen thuộc rồi bấm chạy một lèo.
- **Môi trường:** Máy tính Windows chạy ứng dụng desktop `MASYS Video Downloader` (Wails v2), có GPU (AMD/NVIDIA/Intel) hoặc CPU.
- **Kỳ vọng:** Sau khi tải video xong ở Tab 1, có thể chuyển ngay sang Tab 2 để ghép hàng loạt (hoặc chạy song song cả 2 tab) với giao diện đồng bộ hoàn toàn cùng phong cách của tool gốc.

---

## 3. Luồng người dùng (User Flow — Đã chốt từ Mockup)

### 3.1. Điều hướng tổng thể (2 Tab song song)
- Thanh chuyển tab gọn nhẹ trên cùng: **`⬇ Tải Video`** | **`🎬 Ghép Shorts 1.1x`** (dễ mở rộng thêm các tab edit chuyên biệt khác trong tương lai).
- Chuyển tab dùng ẩn/hiện CSS (`hidden`), **không unmount** → người dùng có thể vừa tải video ở Tab 1 vừa ghép video ở Tab 2 song song mà không bị mất tiến độ hay reset trạng thái.

### 3.2. Chọn thư mục hàng loạt (1 nút duy nhất trên màn hình chính)
1. Người dùng bấm nút **`📂 Chọn thư mục kênh`** (màu xanh cyan đồng bộ giao diện cũ).
2. Mở **Pop-up chọn hàng loạt nhiều dòng** (mặc định có sẵn 4 dòng + nút **`+ Thêm dòng`** không giới hạn):
   - **Trên mỗi dòng**, bấm nút biểu tượng thư mục **`📂 Chọn nguồn`** (màu xanh cyan) → **mở cửa sổ chọn thư mục gốc của Windows** (`runtime.OpenDirectoryDialog`) để chọn **Thư mục lấy Video**.
   - Ngay sau khi chọn xong thư mục lấy Video, **chính nút `📂` trên dòng đó chuyển sang màu cam (`📂 Chọn nơi xuất`)** → bấm tiếp sẽ **mở cửa sổ chọn thư mục gốc của Windows** để chọn **Thư mục xuất** cho riêng kênh đó.
   - Có nút `✕` nhỏ trên từng dòng để xóa/chọn lại dòng nếu bấm nhầm.
3. Chọn xong các dòng mong muốn → bấm **`✓ Thêm vào bảng & Quét video`**:
   - Tool quét đệ quy toàn bộ `.mp4` hợp lệ trong từng thư mục nguồn (tự bỏ qua `.part`, `.csv`, `.txt`), đọc `merge_history.json` (nếu có) để biết bao nhiêu clip đã ghép/còn lại, rồi nạp tất cả vào bảng **`Danh sách Kênh`**.

### 3.3. Quản lý danh sách & Cấu hình
- **Hàng nút thao tác nhanh** (đồng bộ kiểu nút màu của giao diện cũ):
  - **`☑ Chọn tất cả`** (tick toàn bộ kênh còn clip chưa ghép)
  - **`☐ Bỏ chọn tất cả`** (bỏ tick tất cả ô đang tick)
  - **`Xóa chờ (N)`**, **`Xóa xong (M)`**, **`Xóa tất cả`**
- **Bảng `Danh sách Kênh`:**
  - Bộ lọc **`Trạng thái ▾`** dạng **Dropdown xổ xuống** thật sự (`Tất cả`, `Chờ chạy / Đang chạy`, `Hoàn thành`, `Chưa có video (Trống)`).
  - Mỗi dòng kênh gồm:
    - Ô tick chọn chạy đợt này.
    - Tên kênh, số clip gốc / clip còn lại, đường dẫn thư mục xuất (`→ ...`).
    - Badge trạng thái (`Chờ chạy` / `● Đang ghép` / `✓ Hoàn thành` / `Trống`).
    - Thanh tiến độ realtime + số video đã xuất / dự kiến + ước tính thời gian còn lại.
    - Cụm nút thao tác trực tiếp trên dòng:
      - **`🔄 Đổi nguồn`**: **mở cửa sổ chọn thư mục gốc của Windows** để đổi trực tiếp thư mục nguồn cho đúng dòng kênh đó và tự quét lại số clip.
      - **`📂`**: mở thẳng thư mục xuất của kênh đó trong Windows Explorer.
      - **`✕`**: gỡ kênh khỏi danh sách.
  - Chân bảng có thống kê (`X kênh | Y hoàn thành | Z lỗi`), trạng thái realtime video đang xuất, và nút **`Xem log ▾`** (mặc định thu gọn, bấm mới xổ ra).
- **Cài đặt ẩn gọn trong nút `⚙` (góc phải trên):**
  - **Tốc độ (Speed):** mặc định **`1.1x`**, cho phép người dùng tự chỉnh số (`0.5x – 2.0x`) hoặc bấm preset nhanh (`1.0x`, `1.1x`, `1.15x`, `1.2x`, `1.25x`).
  - Số clip tối thiểu / video: mặc định `5`.
  - Thời lượng tối thiểu trước khi tăng tốc: mặc định `60 giây`.
  - Khung hình đầu ra: mặc định `1080×1920 (9:16)`, tùy chọn `1920×1080 (16:9)`.
  - Tùy chọn: *Ghép nốt clip dư cuối nếu tổng `≥ 60s`* (mặc định Bật).

### 3.4. Chạy một lèo & Dừng an toàn
- Hàng nút chính ở đáy bảng (đồng bộ bố cục nút `⬇ Tải` của giao diện cũ):
  - **`▶ Bắt đầu ghép (X kênh • ~Y video)`**: bấm 1 lần, tool chạy **một lèo** lần lượt qua tất cả các kênh đang được tick cho đến khi xuất xong 100% vào đúng thư mục xuất của từng kênh.
  - **`⏹ Dừng chạy`** (tách riêng bên cạnh, sáng lên khi đang chạy): bấm sẽ dừng an toàn ngay sau khi hoàn tất video đang xuất, không làm hỏng file dở và giữ nguyên lịch sử để lần sau chạy tiếp.

---

## 4. Những thứ KHÔNG làm (Out of Scope — v1)
- **Không sửa code hay giao diện chức năng Tải Video cũ** (`app.go`, `frontend/src/App.tsx`).
- **Không có tính năng edit sáng tạo dạng CapCut:** không chèn nhạc nền, không thêm text/phụ đề, không hiệu ứng chuyển cảnh (transition), không cắt gọt clip, không đóng watermark/logo.
- **Không xóa, đổi tên hay di chuyển file video gốc** (chỉ đọc từ thư mục nguồn).
- **Không tự động upload** lên YouTube/TikTok.
- **Không xử lý trên cloud/server:** chạy 100% offline trên máy Windows bằng `ffmpeg`/`ffprobe`.

---

## 5. Kiến trúc kỹ thuật & Tích hợp (Wails v2 — Zero-Touch)

### 5.1. Cấu trúc file dự kiến
```text
New-batch-downloader/
├── app.go                         # GIỮ NGUYÊN 100% (0 dòng sửa)
├── editor.go                      # [MỚI] Backend Go struct VideoEditor (Wails bound)
├── main.go                        # Chỉ thêm Bind(editor) & gọi editor.startup(ctx)
└── frontend/src/
    ├── App.tsx                    # GIỮ NGUYÊN 100% (0 dòng sửa)
    ├── main.tsx                   # Bọc <App /> bằng <AppShell />
    ├── AppShell.tsx               # [MỚI] Thanh chuyển 2 tab, giữ sống song song bằng CSS hidden
    └── editor/                    # [MỚI] Giao diện & state của tab Ghép Shorts
        ├── ShortsMergerTab.tsx
        ├── BatchFolderModal.tsx
        └── types.ts
```

### 5.2. Hợp đồng Backend (`editor.go`)
- **Hộp thoại Windows gốc:**
  - `SelectFolder(title string) (string, error)` → gọi `wailsRuntime.OpenDirectoryDialog(e.ctx, ...)` đảm bảo **100% mọi nút chọn thư mục nguồn, chọn thư mục xuất và nút `🔄 Đổi nguồn` đều mở cửa sổ Windows gốc**.
  - `OpenFolderInExplorer(path string) error` → mở thư mục xuất bằng `explorer.exe`.
- **Quét & chống trùng:**
  - `ScanChannelFolder(srcDir, outDir string) (ChannelInfo, error)` → quét đệ quy `.mp4` hợp lệ, đọc `merge_history.json` (lưu cạnh thư mục xuất hoặc trong thư mục kênh) để tính chính xác `totalClips`, `usedClips`, `doneOutputs`, `estOutputs`.
- **Logic ghép & chống treo:**
  - Trộn ngẫu nhiên các clip chưa dùng; lấy `MinClips` (mặc định `5`), nếu tổng thời lượng gốc `< MinDurationSec` (`60s`) thì bốc thêm từng clip cho tới khi `≥ 60s` thì dừng ngay.
  - Gọi trực tiếp `ffmpeg` / `ffprobe` bằng `exec.CommandContext` (không dùng shell string để tránh lỗi ký tự đặc biệt `＂`, `#`, tiếng Nhật/Việt).
  - Chuẩn hóa từng clip: `scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=30,format=yuv420p` + audio `aresample=48000,aformat=sample_fmts=fltp:channel_layouts=stereo` (tự tạo `anullsrc` nếu clip không có audio).
  - Ghép `concat` + áp tốc độ `setpts=PTS/<speed>,fps=30` và `atempo=<speed>` (mặc định `1.1`).
  - Tự phát hiện GPU encoder (`h264_amf` / `h264_nvenc` / `h264_qsv`), áp **timeout 150 giây/video** → nếu treo hoặc lỗi, tự hủy tiến trình, xóa file dở và **tự fallback sang CPU `libx264`** (`-preset veryfast -crf 20`).
  - Lưu `merge_history.json` ngay sau **mỗi** video thành công.
  - Phát sự kiện realtime về UI qua Wails `EventsEmit` (`editor:progress`, `editor:log`, `editor:channel_done`, `editor:queue_done`).

---

## 6. Định nghĩa hoàn thành (Definition of Done — DoD)
Tính năng được coi là hoàn thành bản v1 khi đạt đủ toàn bộ tiêu chí sau:

1. **Nguyên vẹn chức năng cũ:** `git diff app.go frontend/src/App.tsx` trống hoàn toàn (0 dòng thay đổi); tab `Tải Video` hoạt động và hiển thị y hệt trước khi thêm tính năng mới.
2. **Đúng giao diện & trải nghiệm đã chốt:**
   - Giao diện tab `Ghép Shorts` đồng bộ bảng màu, bo góc, nút bấm với tool gốc.
   - Bấm chọn nguồn, chọn nơi xuất (trong pop-up nhiều dòng) và bấm `🔄 Đổi nguồn` trên bảng đều mở **cửa sổ chọn thư mục Windows gốc**.
   - Đủ 5 nút thao tác nhanh (`Chọn tất cả`, `Bỏ chọn tất cả`, `Xóa chờ`, `Xóa xong`, `Xóa tất cả`), Dropdown lọc `Trạng thái` xổ xuống đúng, cài đặt Speed mặc định `1.1x` và chỉnh được.
3. **Đúng logic ghép & chạy một lèo:**
   - Chọn nhiều kênh → bấm `▶ Bắt đầu ghép` → chạy liền mạch hết các kênh đang tick và xuất đúng vào thư mục xuất tương ứng của từng kênh.
   - Thời lượng gốc luôn `≥ 60s` trước khi áp speed; kiểm tra bằng `ffprobe` độ lệch hình–tiếng `< 50ms`, đúng tốc độ đã cấu hình.
   - 0 clip gốc bị dùng trùng (xác minh qua `merge_history.json`).
4. **Chịu lỗi & khôi phục:**
   - Bấm `⏹ Dừng chạy` giữa chừng → hoàn tất video hiện tại rồi dừng sạch, không để lại file hỏng; chạy lại tiếp tục đúng từ video tiếp theo.
   - Không lỗi với tên file tiếng Nhật/Việt/ký tự đặc biệt (`＂`, `#`), thư mục con sâu, file `.part`, clip không có tiếng, và tự fallback CPU nếu GPU treo quá 150s.
5. **Đóng gói chạy thực tế:** Build thành công bản `.exe` mới bằng Wails trên Windows và test thực tế thành công cả 2 tab trên cùng 1 phiên mở app.
