$ErrorActionPreference = 'SilentlyContinue'
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

Add-Type -AssemblyName System.Runtime.WindowsRuntime | Out-Null

$asTaskGeneric = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and
    $_.GetParameters().Count -eq 1 -and
    $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
})[0]

function Await-WinRT($WinRtTask, $ResultType) {
    $netTask = $asTaskGeneric.MakeGenericMethod($ResultType).Invoke($null, @($WinRtTask))
    $netTask.Wait(3000) | Out-Null
    if ($netTask.IsCompleted -and -not $netTask.IsFaulted) {
        return $netTask.Result
    }
    return $null
}

[Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager, Windows.Media.Control, ContentType = WindowsRuntime] | Out-Null
[Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties, Windows.Media.Control, ContentType = WindowsRuntime] | Out-Null
[Windows.Storage.Streams.IRandomAccessStreamWithContentType, Windows.Storage.Streams, ContentType = WindowsRuntime] | Out-Null
[Windows.Storage.Streams.IInputStream, Windows.Storage.Streams, ContentType = WindowsRuntime] | Out-Null
[Windows.Storage.Streams.IContentTypeProvider, Windows.Storage.Streams, ContentType = WindowsRuntime] | Out-Null

$asStreamForRead = ([System.IO.WindowsRuntimeStreamExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsStreamForRead' -and
    $_.GetParameters().Count -eq 1 -and
    $_.GetParameters()[0].ParameterType.Name -eq 'IInputStream'
})[0]
$contentTypeProp = [Windows.Storage.Streams.IContentTypeProvider, Windows.Storage.Streams, ContentType = WindowsRuntime].GetProperty('ContentType')
$disposeMethod = [System.IDisposable].GetMethod('Dispose')

$script:manager = $null
$script:lastManagerAttempt = [DateTime]::MinValue

$script:lastThumbKey = ""
$script:lastThumbData = ""
$script:thumbRetries = 0

function Reset-Manager {
    $script:manager = $null
    $script:lastThumbKey = ""
    $script:lastThumbData = ""
    $script:thumbRetries = 0
}

function Ensure-Manager([switch]$Force) {
    if ($null -ne $script:manager -and -not $Force) {
        return $script:manager
    }

    $now = [DateTime]::UtcNow
    if (-not $Force -and ($now - $script:lastManagerAttempt).TotalSeconds -lt 3) {
        return $script:manager
    }
    $script:lastManagerAttempt = $now

    try {
        $mgr = Await-WinRT ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager]::RequestAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager])
        if ($null -ne $mgr) {
            $script:manager = $mgr
        } else {
            Reset-Manager
        }
    } catch {
        Reset-Manager
    }
    return $script:manager
}

function Get-ActiveSession($mgr) {
    if ($null -eq $mgr) { return $null }
    $session = $mgr.GetCurrentSession()
    if ($null -ne $session) { return $session }
    $sessions = $mgr.GetSessions()
    if ($null -ne $sessions -and $sessions.Count -gt 0) {
        foreach ($s in $sessions) {
            try {
                $pb = $s.GetPlaybackInfo()
                if ($pb -and $pb.PlaybackStatus.ToString() -eq 'Playing') {
                    return $s
                }
            } catch {}
        }
        return $sessions[0]
    }
    return $null
}

Ensure-Manager -Force | Out-Null

function Read-Thumbnail($thumbRef) {
    if ($null -eq $thumbRef) { return "" }
    $stream = $null
    $netStream = $null
    $ms = $null
    try {
        $stream = Await-WinRT ($thumbRef.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
        if ($null -eq $stream) { return "" }
        $rawType = ""
        try { $rawType = [string]$contentTypeProp.GetValue($stream) } catch {}
        $contentType = ($rawType -split '[,;]')[0].Trim()
        if ([string]::IsNullOrEmpty($contentType)) { $contentType = "image/jpeg" }

        $netStream = $asStreamForRead.Invoke($null, @($stream))
        if ($null -eq $netStream) { return "" }
        $ms = New-Object System.IO.MemoryStream
        $buf = New-Object byte[] 16384
        $total = 0
        while (($n = $netStream.Read($buf, 0, $buf.Length)) -gt 0) {
            $total += $n
            if ($total -gt 1048576) { return "" }
            $ms.Write($buf, 0, $n)
        }
        if ($total -eq 0) { return "" }
        return "data:$contentType;base64," + [Convert]::ToBase64String($ms.ToArray())
    } catch {
        return ""
    } finally {
        if ($null -ne $ms) { $ms.Dispose() }
        if ($null -ne $netStream) { $netStream.Dispose() }
        if ($null -ne $stream) { try { $disposeMethod.Invoke($stream, $null) | Out-Null } catch {} }
    }
}

function Get-MediaSnapshot {
    $mgr = Ensure-Manager
    if ($null -eq $mgr) {
        return @{ hasSession = $false; status = "Unavailable" }
    }

    $session = $null
    try {
        $session = Get-ActiveSession $mgr
    } catch {
        Reset-Manager
        $mgr = Ensure-Manager -Force
        if ($null -eq $mgr) {
            return @{ hasSession = $false; status = "Unavailable" }
        }
        try {
            $session = Get-ActiveSession $mgr
        } catch {
            Reset-Manager
            return @{ hasSession = $false; status = "Unavailable" }
        }
    }

    if ($null -eq $session) {
        $script:lastThumbKey = ""
        $script:lastThumbData = ""
        $script:thumbRetries = 0
        return @{ hasSession = $false; status = "Idle" }
    }

    try {
        $props = Await-WinRT ($session.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
        $playback = $session.GetPlaybackInfo()
        $timeline = $session.GetTimelineProperties()
    } catch {
        Reset-Manager
        return @{ hasSession = $false; status = "Unavailable" }
    }

    $title = if ($props) { [string]$props.Title } else { "" }
    $artist = if ($props) { [string]$props.Artist } else { "" }
    $album = if ($props) { [string]$props.AlbumTitle } else { "" }
    $status = if ($playback) { $playback.PlaybackStatus.ToString() } else { "Unknown" }

    $rate = 1.0
    if ($playback -and $null -ne $playback.PlaybackRate -and [double]$playback.PlaybackRate -gt 0) {
        $rate = [double]$playback.PlaybackRate
    }

    $posSec = 0.0
    $durSec = 0.0
    $posUpdatedAt = [int64]0
    if ($timeline) {
        $posSec = [Math]::Max(0, $timeline.Position.TotalSeconds)
        $durSec = [Math]::Max(0, $timeline.EndTime.TotalSeconds)
        if ($durSec -gt 0 -and $posSec -gt $durSec) {
            $posSec = $durSec
        }
        $lastUpdated = $timeline.LastUpdatedTime
        if ($null -ne $lastUpdated -and $lastUpdated.Year -gt 1970) {
            $posUpdatedAt = $lastUpdated.ToUnixTimeMilliseconds()
        }
    }

    $thumbKey = "$artist|$title|$album"
    if ($thumbKey -ne $script:lastThumbKey) {
        $script:lastThumbKey = $thumbKey
        $script:thumbRetries = 0
        $script:lastThumbData = if ($props -and $props.Thumbnail) { Read-Thumbnail $props.Thumbnail } else { "" }
    } elseif ([string]::IsNullOrEmpty($script:lastThumbData) -and $script:thumbRetries -lt 5 -and $props -and $props.Thumbnail) {
        $script:thumbRetries++
        $script:lastThumbData = Read-Thumbnail $props.Thumbnail
    }

    return @{
        hasSession        = $true
        title             = $title
        artist            = $artist
        album             = $album
        appId             = [string]$session.SourceAppUserModelId
        status            = $status
        positionSec       = [Math]::Round($posSec, 2)
        positionUpdatedAt = $posUpdatedAt
        durationSec       = [Math]::Round($durSec, 2)
        playbackRate      = [Math]::Round($rate, 2)
        thumbnail         = $script:lastThumbData
    }
}

function Invoke-MediaAction($action) {
    $mgr = Ensure-Manager
    if ($null -eq $mgr) { return @{ ok = $false; error = "SMTC manager unavailable" } }
    $session = $null
    try {
        $session = Get-ActiveSession $mgr
    } catch {
        Reset-Manager
        $mgr = Ensure-Manager -Force
        if ($null -ne $mgr) {
            try { $session = Get-ActiveSession $mgr } catch { Reset-Manager }
        }
    }
    if ($null -eq $session) { return @{ ok = $false; error = "No active media session" } }

    $ok = $false
    try {
        switch ($action) {
            "play_pause" { $ok = Await-WinRT ($session.TryTogglePlayPauseAsync()) ([bool]) }
            "play"       { $ok = Await-WinRT ($session.TryPlayAsync()) ([bool]) }
            "pause"      { $ok = Await-WinRT ($session.TryPauseAsync()) ([bool]) }
            "next"       { $ok = Await-WinRT ($session.TrySkipNextAsync()) ([bool]) }
            "prev"       { $ok = Await-WinRT ($session.TrySkipPreviousAsync()) ([bool]) }
            default      { return @{ ok = $false; error = "Unknown action: $action" } }
        }
    } catch {
        Reset-Manager
        return @{ ok = $false; error = "SMTC action failed" }
    }
    Start-Sleep -Milliseconds 120
    return @{ ok = [bool]$ok; state = (Get-MediaSnapshot) }
}

while ($true) {
    $line = [Console]::In.ReadLine()
    if ($null -eq $line) { break }
    $cmd = $line.Trim()
    if ($cmd -eq "quit") { break }
    if ($cmd -eq "poll") {
        try {
            $snap = Get-MediaSnapshot
        } catch {
            Reset-Manager
            $snap = @{ hasSession = $false; status = "Unavailable" }
        }
        [Console]::Out.WriteLine(($snap | ConvertTo-Json -Compress -Depth 4))
        [Console]::Out.Flush()
    } elseif ($cmd.StartsWith("action:")) {
        $act = $cmd.Substring(7)
        try {
            $res = Invoke-MediaAction $act
        } catch {
            Reset-Manager
            $res = @{ ok = $false; error = "SMTC worker error" }
        }
        [Console]::Out.WriteLine(($res | ConvertTo-Json -Compress -Depth 5))
        [Console]::Out.Flush()
    }
}
