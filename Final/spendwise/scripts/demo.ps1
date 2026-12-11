# Spendwise end-to-end demo (Windows PowerShell).
#
#   .\scripts\demo.ps1
#   .\scripts\demo.ps1 -BaseUrl http://localhost:8080
#
# Requires PowerShell 5.1+ and curl.exe (shipped with Windows 10/11).

[CmdletBinding()]
param(
    [string]$BaseUrl = "http://localhost:8080",
    # A unique user per run keeps the numbers reproducible; pass -Email
    # demo@spendwise.local to reuse a fixed account (the Google Sheets demo
    # uses that one).
    [string]$Email = "",
    [string]$Password = "demo-password-123",
    [string]$Month = (Get-Date -Format "yyyy-MM")
)

if ([string]::IsNullOrWhiteSpace($Email)) {
    $Email = "demo+$(Get-Date -Format 'yyyyMMddHHmmss')@spendwise.local"
}

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$from = "$Month-01"
$to = (Get-Date -Date "$($from)T00:00:00").AddMonths(1).AddDays(-1).ToString("yyyy-MM-dd")

function Say($text) {
    Write-Host ""
    Write-Host "== $text ==" -ForegroundColor Cyan
}

function Ok($text) { Write-Host $text -ForegroundColor Green }
function Warn($text) { Write-Host $text -ForegroundColor Yellow }
function Fail($text) { Write-Host $text -ForegroundColor Red; exit 1 }

function Api {
    param(
        [string]$Method,
        [string]$Path,
        $Body = $null,
        [string]$Token = $null
    )

    $headers = @{ "Content-Type" = "application/json" }
    if ($Token) { $headers["Authorization"] = "Bearer $Token" }

    $url = "$BaseUrl$Path"
    try {
        if ($null -ne $Body) {
            $json = if ($Body -is [string]) { $Body } else { $Body | ConvertTo-Json -Depth 6 -Compress }
            # Send UTF-8 bytes explicitly: PowerShell 5.1 would otherwise encode
            # a string body with the ANSI code page and corrupt Cyrillic names.
            $bytes = [System.Text.Encoding]::UTF8.GetBytes($json)
            $response = Invoke-WebRequest -Uri $url -Method $Method -Headers $headers -Body $bytes -UseBasicParsing
        }
        else {
            $response = Invoke-WebRequest -Uri $url -Method $Method -Headers $headers -UseBasicParsing
        }
        return [pscustomobject]@{
            Status  = [int]$response.StatusCode
            Body    = $response.Content
            Headers = $response.Headers
        }
    }
    catch [System.Net.WebException] {
        $webResponse = $_.Exception.Response
        if ($null -eq $webResponse) { throw }

        # PowerShell 5.1 may already have consumed the error body; the parsed
        # text is then available in ErrorDetails, the raw stream otherwise.
        $content = $_.ErrorDetails.Message
        if ([string]::IsNullOrEmpty($content)) {
            $stream = $webResponse.GetResponseStream()
            if ($null -ne $stream) {
                $reader = New-Object System.IO.StreamReader($stream)
                $content = $reader.ReadToEnd()
                $reader.Dispose()
            }
        }

        $status = [int]$webResponse.StatusCode
        $responseHeaders = @{}
        foreach ($key in $webResponse.Headers.AllKeys) { $responseHeaders[$key] = $webResponse.Headers[$key] }
        return [pscustomobject]@{ Status = $status; Body = $content; Headers = $responseHeaders }
    }
}

Say "1. Waiting for the gateway"
$ready = $false
for ($i = 0; $i -lt 60; $i++) {
    try {
        $ping = Api -Method Get -Path "/ping"
        if ($ping.Status -eq 200) { $ready = $true; break }
    }
    catch { }
    Start-Sleep -Seconds 1
}
if (-not $ready) { Fail "the gateway did not answer at $BaseUrl/ping" }
Ok "GET /ping -> 200"
Write-Host $ping.Body

Say "2. Register the demo user (409 when it already exists)"
$registerBody = @{ email = $Email; password = $Password; name = "Demo User" }
$result = Api -Method Post -Path "/api/auth/register" -Body $registerBody
switch ($result.Status) {
    201 { Ok "registered $Email" }
    409 { Warn "user already exists, logging in" }
    default { Fail "unexpected status $($result.Status): $($result.Body)" }
}

Say "3. Log in and obtain a JWT"
$result = Api -Method Post -Path "/api/auth/login" -Body @{ email = $Email; password = $Password }
if ($result.Status -ne 200) { Fail "login failed: $($result.Status) $($result.Body)" }
$token = ($result.Body | ConvertFrom-Json).access_token
if (-not $token) { Fail "no access_token in the response" }
Ok "JWT received ($($token.Length) characters)"

$result = Api -Method Get -Path "/api/auth/me" -Token $token
Ok "GET /api/auth/me -> $($result.Status)"

Say "4. Upsert budgets for $Month"
foreach ($budget in @(@{ category = "Продукты"; amount = 15000.00 }, @{ category = "Кафе"; amount = 5000.00 }, @{ category = "Транспорт"; amount = 3000.00 })) {
    $body = @{ category = $budget.category; period = $Month; amount = $budget.amount }
    $result = Api -Method Post -Path "/api/budgets" -Body $body -Token $token
    if ($result.Status -eq 201) { Ok "budget $($budget.category) created" }
    elseif ($result.Status -eq 200) { Ok "budget $($budget.category) updated (upsert)" }
    else { Fail "budget $($budget.category) -> $($result.Status): $($result.Body)" }
}

Say "5. Add transactions; the third one breaks the budget rule"
$first = Api -Method Post -Path "/api/transactions" -Body @{ amount = 4000.00; category = "Продукты"; description = "Пятёрочка"; date = $from; kind = "expense" } -Token $token
Ok "4000.00 -> $($first.Status)"
$second = Api -Method Post -Path "/api/transactions" -Body @{ amount = 6000.00; category = "Продукты"; description = "Перекрёсток"; date = $from; kind = "expense" } -Token $token
Ok "6000.00 -> $($second.Status)"
$third = Api -Method Post -Path "/api/transactions" -Body @{ amount = 7000.00; category = "Продукты"; description = "Азбука вкуса"; date = $from; kind = "expense" } -Token $token
if ($third.Status -eq 409) {
    Ok "7000.00 -> 409, transaction rejected: $(($third.Body | ConvertFrom-Json).error.message)"
}
else {
    Fail "expected 409 budget_exceeded, got $($third.Status): $($third.Body)"
}

$cafe = Api -Method Post -Path "/api/transactions" -Body @{ amount = 2500.00; category = "Кафе"; description = "Обед"; date = $from } -Token $token
Ok "2500.00 cafe -> $($cafe.Status)"
$income = Api -Method Post -Path "/api/transactions" -Body @{ kind = "income"; amount = 120000.00; category = "Зарплата"; description = "Аванс"; date = $from } -Token $token
Ok "income 120000.00 -> $($income.Status)"

Say "6. Report: cache MISS, then cache HIT"
$summary = Api -Method Get -Path "/api/reports/summary?from=$from&to=$to" -Token $token
Ok "first call -> $($summary.Status), X-Cache=$($summary.Headers['X-Cache'])"
Write-Host $summary.Body
$summary2 = Api -Method Get -Path "/api/reports/summary?from=$from&to=$to" -Token $token
Ok "second call -> $($summary2.Status), X-Cache=$($summary2.Headers['X-Cache']) (served from Redis)"

Say "7. Bulk import through the worker pool"
$bulk = Api -Method Post -Path "/api/transactions/bulk" -Token $token -Body @{
    items = @(
        @{ amount = 900.00; category = "Транспорт"; description = "Метро"; date = $from },
        @{ amount = 400.00; category = "Транспорт"; description = "Автобус"; date = $from },
        @{ amount = 9000.00; category = "Транспорт"; description = "Такси"; date = $from }
    )
}
$bulkJson = $bulk.Body | ConvertFrom-Json
Ok "bulk -> $($bulk.Status): accepted=$($bulkJson.accepted) rejected=$($bulkJson.rejected)"

Say "8. CSV import with a broken row"
$csv = "date,category,amount,description,kind`n$from,Кафе,320.50,Кофе,`n$from,Кафе,abc,Битая строка,`n"
$importResult = $null
try {
    $importResult = Invoke-WebRequest -Uri "$BaseUrl/api/transactions/import" -Method Post `
        -Headers @{ "Authorization" = "Bearer $token"; "Content-Type" = "text/csv" } `
        -Body ([System.Text.Encoding]::UTF8.GetBytes($csv)) -UseBasicParsing
    Ok "CSV import -> $([int]$importResult.StatusCode)"
    Write-Host $importResult.Content
}
catch [System.Net.WebException] {
    $webResponse = $_.Exception.Response
    $reader = New-Object System.IO.StreamReader($webResponse.GetResponseStream())
    Fail "CSV import -> $([int]$webResponse.StatusCode): $($reader.ReadToEnd())"
}

Say "9. CSV export"
$exportPath = Join-Path (Get-Location) "demo-export.csv"
$exportResult = Invoke-WebRequest -Uri "$BaseUrl/api/transactions/export.csv?from=$from&to=$to" `
    -Headers @{ "Authorization" = "Bearer $token" } -UseBasicParsing
[System.IO.File]::WriteAllText($exportPath, $exportResult.Content, [System.Text.Encoding]::UTF8)
Ok "export -> $([int]$exportResult.StatusCode), saved to $exportPath"
(Get-Content $exportPath -TotalCount 4) | ForEach-Object { Write-Host $_ }

Say "10. Final report (the cache was invalidated by the writes above)"
$final = Api -Method Get -Path "/api/reports/summary?from=$from&to=$to&refresh=true" -Token $token
Ok "report -> $($final.Status)"
Write-Host $final.Body

Say "Done"
Ok "Everything above is also documented in README.md and docs/google-sheets-demo.md."
