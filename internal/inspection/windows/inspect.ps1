$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$path = $env:REGISTRYCTL_MSI
$get = [System.Reflection.BindingFlags]::GetProperty

function Read-MsiProperty([string]$key) {
    $query = 'SELECT `Value` FROM `Property` WHERE `Property`=''{0}''' -f $key
    $view = $db.OpenView($query)
    [void]$view.Execute()
    $row = $view.Fetch()
    $value = ''
    if ($null -ne $row) {
        $value = $row.GetType().InvokeMember('StringData', $get, $null, $row, @(1))
    }
    [void]$view.Close()
    return [string]$value
}

# Query the closed file before Windows Installer acquires a database handle.
# Use the system modules belonging to this Windows PowerShell process.
$env:PSModulePath = Join-Path $PSHOME 'Modules'
try {
    $sig = Get-AuthenticodeSignature -LiteralPath $path
    $cert = ''
    if ($sig.SignerCertificate) {
        $cert = [Convert]::ToBase64String($sig.SignerCertificate.RawData)
    }
} catch { exit 42 }

try {
    $installer = New-Object -ComObject WindowsInstaller.Installer
    $db = $installer.OpenDatabase($path, 0)
    $version = Read-MsiProperty 'ProductVersion'
    $product = Read-MsiProperty 'ProductCode'
    $upgrade = Read-MsiProperty 'UpgradeCode'
    $publisher = Read-MsiProperty 'Manufacturer'
    $comments = Read-MsiProperty 'ARPCOMMENTS'
    if (!$comments) { $comments = Read-MsiProperty 'Comments' }
} catch { exit 41 }

# An MSI can omit its summary stream. A requested comments mapping still
# requires a nonempty value in the worker.
if (!$comments) {
    try {
        $summary = $db.GetType().InvokeMember('SummaryInformation', $get, $null, $db, @(0))
        $comments = $summary.GetType().InvokeMember('Property', $get, $null, $summary, @(6))
    } catch { $comments = '' }
}

$result = [ordered]@{
    version = [string]$version
    product = [string]$product
    upgrade = [string]$upgrade
    publisher = [string]$publisher
    comments = [string]$comments
    status = [string]$sig.Status
    certificate = $cert
    build = [Environment]::OSVersion.Version.ToString()
}
[Console]::Out.Write((ConvertTo-Json -InputObject $result -Compress))
