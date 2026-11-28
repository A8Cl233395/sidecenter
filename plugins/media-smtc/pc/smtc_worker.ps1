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
[Windows.Storage.Streams.DataReader, Windows.Storage.Streams, ContentType = WindowsRuntime] | Out-Null

$manager = Await-WinRT ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager]::RequestAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager])

$lastThumbKey = ""
$lastThumbData = ""

function Read-Thumbnail($thumbRef) {
    if ($null -eq $thumbRef) { return "" }
    try {
        $stream = Await-WinRT ($thumbRef.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
        if ($null -eq $stream) { return "" }
        $size = [uint32]$stream.Size
        if ($size -eq 0 -or $size -gt 1048576) {
            $stream.Dispose()
            return ""
        }
        $reader = [Windows.Storage.Streams.DataReader]::new($stream.GetInputStreamAt(0))
        $null = Await-WinRT ($reader.LoadAsync($size)) ([uint32])
        $bytes = New-Object byte[] $size
        $reader.ReadBytes($bytes)
        $contentType = $stream.ContentType
        if ([string]::IsNullOrEmpty($contentType)) { $contentType = "image/jpeg" }
        $reader.Dispose()
        $stream.Dispose()
        return "data:$contentType;base64," + [Convert]::ToBase64String($bytes)
    } catch {
        return ""
    }
}

function Get-MediaSnapshot {
    if ($null -eq $manager) {
        return @{ hasSession = $false; status = "Unavailable" }
    }
    $session = $manager.GetCurrentSession()
    if ($null -eq $session) {
        $script:lastThumbKey = ""
        $script:lastThumbData = ""
        return @{ hasSession = $false; status = "Idle" }
    }

    $props = Await-WinRT ($session.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
    $playback = $session.GetPlaybackInfo()
    $timeline = $session.GetTimelineProperties()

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
        $script:lastThumbData = if ($props -and $props.Thumbnail) { Read-Thumbnail $props.Thumbnail } else { "" }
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
    if ($null -eq $manager) { return @{ ok = $false; error = "SMTC manager unavailable" } }
    $session = $manager.GetCurrentSession()
    if ($null -eq $session) { return @{ ok = $false; error = "No active media session" } }

    $ok = $false
    switch ($action) {
        "play_pause" { $ok = Await-WinRT ($session.TryTogglePlayPauseAsync()) ([bool]) }
        "play"       { $ok = Await-WinRT ($session.TryPlayAsync()) ([bool]) }
        "pause"      { $ok = Await-WinRT ($session.TryPauseAsync()) ([bool]) }
        "next"       { $ok = Await-WinRT ($session.TrySkipNextAsync()) ([bool]) }
        "prev"       { $ok = Await-WinRT ($session.TrySkipPreviousAsync()) ([bool]) }
        default      { return @{ ok = $false; error = "Unknown action: $action" } }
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
        $snap = Get-MediaSnapshot
        [Console]::Out.WriteLine(($snap | ConvertTo-Json -Compress -Depth 4))
        [Console]::Out.Flush()
    } elseif ($cmd.StartsWith("action:")) {
        $act = $cmd.Substring(7)
        $res = Invoke-MediaAction $act
        [Console]::Out.WriteLine(($res | ConvertTo-Json -Compress -Depth 5))
        [Console]::Out.Flush()
    }
}
