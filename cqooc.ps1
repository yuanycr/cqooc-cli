# cqooc-cli 交互式菜单
# 由 启动.bat 调用；也可以直接：powershell -ExecutionPolicy Bypass -File cqooc.ps1
param(
    [switch]$Test   # 只检查脚本能否运行，不进入交互
)

$ErrorActionPreference = 'Stop'
try {
    [Console]::OutputEncoding = [Text.Encoding]::UTF8
    $OutputEncoding = [Text.Encoding]::UTF8
} catch { }

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

$exe = Join-Path $root 'cqooc-cli.exe'
$cfg = Join-Path $root 'cqooc.json'
$lastKcidFile = Join-Path $root '.last-kcid'

function Write-Title($text) {
    Write-Host ''
    Write-Host ('=' * 56) -ForegroundColor DarkGray
    Write-Host "  $text" -ForegroundColor Cyan
    Write-Host ('=' * 56) -ForegroundColor DarkGray
}

function Write-Ok($text) { Write-Host "  $text" -ForegroundColor Green }
function Write-Warn2($text) { Write-Host "  $text" -ForegroundColor Yellow }
function Write-Err2($text) { Write-Host "  $text" -ForegroundColor Red }

function Test-Ready {
    if (-not (Test-Path $exe)) {
        Write-Err2 "找不到 cqooc-cli.exe，请先在这个目录执行：go build -o cqooc-cli.exe ."
        return $false
    }
    if (-not (Test-Path $cfg)) {
        Write-Warn2 "没有配置文件，正在生成模板…"
        & $exe init
        Write-Warn2 "请编辑 cqooc.json 填好账号密码（以及 ai.apiKey），然后重新运行本脚本。"
        Write-Host "  配置路径：$cfg"
        return $false
    }
    return $true
}

function Get-LastKcid {
    if (Test-Path $lastKcidFile) {
        return (Get-Content $lastKcidFile -Raw).Trim()
    }
    return ''
}

function Save-LastKcid($kcid) {
    if ($kcid) { Set-Content -Path $lastKcidFile -Value $kcid -Encoding ascii }
}

function Ask-Kcid {
    $last = Get-LastKcid
    if ($last) {
        Write-Host "  KCID（直接回车 = $last）：" -NoNewline
    } else {
        Write-Host "  KCID（从「查看课程」里复制）：" -NoNewline
    }
    $v = Read-Host
    if ([string]::IsNullOrWhiteSpace($v)) { $v = $last }
    if (-not [string]::IsNullOrWhiteSpace($v)) { Save-LastKcid $v.Trim() }
    return $v.Trim()
}

function Pause-Any {
    Write-Host ''
    Write-Host '  按回车返回菜单…' -ForegroundColor DarkGray -NoNewline
    Read-Host | Out-Null
}

# ---------------- 各功能 ----------------

function Do-Login {
    Write-Title '登录'
    & $exe login
    Pause-Any
}

function Do-Courses {
    Write-Title '课程列表'
    & $exe courses
    Write-Host ''
    Write-Host '  把第一列（ID）复制下来，后面刷课要用。' -ForegroundColor DarkGray
    Pause-Any
}

function Do-Tree {
    Write-Title '章节树'
    $k = Ask-Kcid
    if (-not $k) { return Pause-Any }
    & $exe tree $k
    Pause-Any
}

function Do-Progress {
    Write-Title '课时进度'
    $k = Ask-Kcid
    if (-not $k) { return Pause-Any }
    & $exe progress $k
    Pause-Any
}

function Do-Forum {
    Write-Title '讨论状态'
    $k = Ask-Kcid
    if (-not $k) { return Pause-Any }
    & $exe forum $k
    Pause-Any
}

function Do-Run {
    Write-Title '刷课'
    $k = Ask-Kcid
    if (-not $k) { return Pause-Any }

    Write-Host ''
    Write-Host '  模式：' -NoNewline
    Write-Host '1 = 普通（真实时长）  2 = 暴力（秒刷）  3 = 多任务点（并发）' -ForegroundColor DarkGray
    Write-Host '  选择 [1/2/3]（默认 2）：' -NoNewline
    $mode = Read-Host
    if ([string]::IsNullOrWhiteSpace($mode)) { $mode = '2' }
    if ($mode -notin @('1', '2', '3')) { $mode = '2' }

    Write-Host '  本次最多刷几节（直接回车 = 全部）：' -NoNewline
    $max = Read-Host
    if ([string]::IsNullOrWhiteSpace($max)) { $max = '0' }

    Write-Host ''
    if ($mode -eq '1') {
        Write-Warn2 '普通模式按视频真实时长跑，一门 6 小时的课要跑 6 小时。可以随时 Ctrl+C 中断。'
    }
    Write-Host "  即将执行：刷课（模式 $mode，上限 $max 节，KCID=$k）" -ForegroundColor Yellow
    Write-Host '  确认执行？[y/N]：' -NoNewline
    $ok = Read-Host
    if ($ok -notin @('y', 'Y')) {
        Write-Host '  已取消。' -ForegroundColor DarkGray
        return Pause-Any
    }

    if ($max -eq '0') {
        & $exe run --video $mode --reply 0 $k
    } else {
        & $exe run --video $mode --reply 0 --max $max $k
    }
    Pause-Any
}

function Do-Reply {
    Write-Title '回帖'
    $k = Ask-Kcid
    if (-not $k) { return Pause-Any }

    Write-Host ''
    Write-Host '  1 = 空跑（只生成，不发送，看看内容）' -ForegroundColor DarkGray
    Write-Host '  2 = 真发（未回复的话题全部处理）' -ForegroundColor DarkGray
    Write-Host '  3 = 空跑并导出对照报告' -ForegroundColor DarkGray
    Write-Host '  选择 [1/2/3]（默认 1）：' -NoNewline
    $pick = Read-Host
    if ([string]::IsNullOrWhiteSpace($pick)) { $pick = '1' }

    if ($pick -eq '1') {
        & $exe replyall --dry $k
    } elseif ($pick -eq '3') {
        $rep = Join-Path $root 'report.md'
        & $exe replyall --dry --report $rep $k
        if (Test-Path $rep) { Write-Ok "报告已生成：$rep" }
    } elseif ($pick -eq '2') {
        Write-Host ''
        Write-Warn2 '这会真的往课程讨论区发帖，每条间隔 30~90 秒。'
        Write-Host '  确认发送？[y/N]：' -NoNewline
        $ok = Read-Host
        if ($ok -notin @('y', 'Y')) {
            Write-Host '  已取消。' -ForegroundColor DarkGray
            return Pause-Any
        }
        & $exe replyall $k
    } else {
        Write-Host '  没听懂，已取消。' -ForegroundColor DarkGray
    }
    Pause-Any
}

function Set-CourseFilter($key, $names) {
    $arrText = '[]'
    if ($names.Count -gt 0) {
        $arrText = '[' + (($names | ForEach-Object { '"' + $_ + '"' }) -join ', ') + ']'
    }
    $raw = Get-Content $cfg -Raw -Encoding UTF8
    $pat = '"' + $key + '"\s*:\s*\[[^\]]*\]'
    $rep = '"' + $key + '": ' + $arrText
    $new = [regex]::Replace($raw, $pat, $rep)
    [IO.File]::WriteAllText($cfg, $new, (New-Object Text.UTF8Encoding($false)))
}

function Do-PickCourses {
    Write-Title '选择课程'
    $jsonText = (& $exe courses --json) -join "`n"
    if (-not $jsonText) { Write-Err2 '取课程失败'; return Pause-Any }
    $parsed = ConvertFrom-Json -InputObject $jsonText
    $list = @($parsed)
    if ($list.Count -eq 0) { Write-Err2 '课程列表为空'; return Pause-Any }

    for ($i = 0; $i -lt $list.Count; $i++) {
        $st = if ($list[$i].status -eq '1') { '进行中' } else { '已结束' }
        Write-Host ("   {0}. [{1}] {2}" -f ($i + 1), $st, $list[$i].name) -NoNewline
        Write-Host ("    " + $list[$i].school) -ForegroundColor DarkGray
    }

    Write-Host ''
    Write-Host '   1  只刷选中的课程' -ForegroundColor DarkGray
    Write-Host '   2  排除选中的课程' -ForegroundColor DarkGray
    Write-Host '   3  清空筛选（处理全部）' -ForegroundColor DarkGray
    Write-Host '   模式 [1/2/3]（回车返回）：' -NoNewline
    $mode = Read-Host
    if ([string]::IsNullOrWhiteSpace($mode)) { return Pause-Any }

    if ($mode -eq '3') {
        Set-CourseFilter 'includeCourses' @()
        Set-CourseFilter 'excludeCourses' @()
        Write-Ok '已清空筛选：将处理全部课程'
        return Pause-Any
    }
    if ($mode -notin @('1', '2')) { Write-Warn2 '无效选择'; return Pause-Any }

    Write-Host ''
    Write-Host '   输入编号（逗号分隔，如 1,3；all=全部）：' -NoNewline
    $sel = Read-Host
    if ([string]::IsNullOrWhiteSpace($sel)) { return Pause-Any }

    if ($sel -eq 'all') {
        $idx = 1..$list.Count
    } else {
        $idx = @()
        foreach ($part in $sel.Split(',')) {
            $n = 0
            if ([int]::TryParse($part.Trim(), [ref]$n) -and $n -ge 1 -and $n -le $list.Count) {
                $idx += $n
            }
        }
    }
    if ($idx.Count -eq 0) { Write-Warn2 '没有识别到有效编号，已取消'; return Pause-Any }

    $names = @($idx | ForEach-Object { $list[$_ - 1].name })
    if ($mode -eq '1') {
        Set-CourseFilter 'includeCourses' $names
        Set-CourseFilter 'excludeCourses' @()
        Write-Ok ('只刷：' + ($names -join '、'))
    } else {
        Set-CourseFilter 'excludeCourses' $names
        Set-CourseFilter 'includeCourses' @()
        Write-Ok ('排除：' + ($names -join '、'))
    }
    Pause-Any
}

function Do-Config {
    Write-Title '配置文件'
    Write-Host "  $cfg"
    Write-Host ''
    Write-Host '  用记事本打开编辑？[y/N]：' -NoNewline
    $ok = Read-Host
    if ($ok -in @('y', 'Y')) { Start-Process notepad.exe $cfg }
    Pause-Any
}

function Show-Status {
    if (-not (Test-Path $cfg)) { return }
    $raw = Get-Content $cfg -Raw -Encoding UTF8
    $vm = '?'; if ($raw -match '"videoModel"\s*:\s*(\d)') { $vm = $matches[1] }
    $rm = '?'; if ($raw -match '"replyModel"\s*:\s*(\d)') { $rm = $matches[1] }
    $ak = '未填'; if ($raw -match '"apiKey"\s*:\s*"[^"]+"') { $ak = '已填' }

    $vmText = switch ($vm) { '0' { '不刷' } '1' { '普通' } '2' { '暴力' } default { $vm } }
    $rmText = switch ($rm) { '0' { '不回帖' } '1' { 'AI 回帖' } default { $rm } }

    $filter = '全部课程'
    if ($raw -match '"includeCourses"\s*:\s*\[([^\]]*)\]') {
        $inc = $matches[1].Trim()
        if ($inc) { $filter = '只刷 ' + $inc }
    }
    if ($raw -match '"excludeCourses"\s*:\s*\[([^\]]*)\]') {
        $exc = $matches[1].Trim()
        if ($exc) { $filter = '排除 ' + $exc }
    }

    Write-Host ("  配置：刷课=" + $vmText + "　回帖=" + $rmText + "　API=" + $ak + "　" + $filter) -ForegroundColor DarkGray
}

function Show-Menu {
    Clear-Host
    Write-Host ''
    Write-Host '   cqooc-cli  重庆智慧教育平台课程工具' -ForegroundColor Cyan
    Show-Status
    Write-Host ''
    Write-Host '   1  登录'
    Write-Host '   2  查看课程列表        （拿 KCID）'
    Write-Host '   3  查看章节树'
    Write-Host '   4  查看课时进度'
    Write-Host '   5  刷课'
    Write-Host '   6  回帖                （AI 生成）'
    Write-Host '   7  查看讨论状态'
    Write-Host '   8  选择要刷的课程
   9  打开配置文件'
    Write-Host '   0  退出'
    Write-Host ''
    Write-Host '   选择：' -NoNewline -ForegroundColor Yellow
}

# ---------------- 主循环 ----------------

if ($Test) {
    Show-Menu
    Write-Host ''
    Write-Host '  [测试模式] 脚本可正常运行，未进入交互。' -ForegroundColor Green
    exit 0
}

if (-not (Test-Ready)) {
    Write-Host ''
    Read-Host '  按回车退出' | Out-Null
    exit 1
}

while ($true) {
    Show-Menu
    $choice = Read-Host
    switch ($choice) {
        '1' { Do-Login }
        '2' { Do-Courses }
        '3' { Do-Tree }
        '4' { Do-Progress }
        '5' { Do-Run }
        '6' { Do-Reply }
        '7' { Do-Forum }
        '8' { Do-PickCourses }
        '9' { Do-Config }
        '0' { Write-Host '  再见。' -ForegroundColor DarkGray; exit 0 }
        default { }
    }
}