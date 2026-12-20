$ErrorActionPreference='Stop'
[Console]::OutputEncoding=New-Object System.Text.UTF8Encoding($false)
$path=$env:REGISTRYCTL_MSI
$installer=New-Object -ComObject WindowsInstaller.Installer
$db=$installer.OpenDatabase($path,0)
function Property([string]$key) {
 $query='SELECT `Value` FROM `Property` WHERE `Property`=''{0}''' -f $key
 $view=$db.OpenView($query)
 $view.Execute()
 $row=$view.Fetch()
 if ($null -ne $row) { $row.StringData(1) }
 $view.Close()
}
$comments=Property 'ARPCOMMENTS'
if (!$comments) { $comments=Property 'Comments' }
if (!$comments) { $comments=$db.SummaryInformation(0).Property(6) }
$sig=Get-AuthenticodeSignature -LiteralPath $path
$cert=''
if ($sig.SignerCertificate) { $cert=[Convert]::ToBase64String($sig.SignerCertificate.RawData) }
[ordered]@{
 version=[string](Property 'ProductVersion')
 product=[string](Property 'ProductCode')
 upgrade=[string](Property 'UpgradeCode')
 publisher=[string](Property 'Manufacturer')
 comments=[string]$comments
 status=[string]$sig.Status
 certificate=$cert
 build=[Environment]::OSVersion.Version.ToString()
} | ConvertTo-Json -Compress
