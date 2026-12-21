# Android CLI golden fixtures

Captured from a real `android` CLI (version 1.1.17205650, launcher_version
0.7.15232955) on macOS against an APK built with `aapt2 link` from the standard
Android manifest fixture:

```
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="org.example.hivetest" android:versionCode="1">
  <uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35"/>
  <application android:hasCode="false"/>
</manifest>
```

- `android-version.txt` — `android --version` stdout.
- `android-info.txt` — `android info` stdout. The SDK path is a placeholder; the
  field format matters, not the host path.
- `android-analyze-basic.json` — `android analyze --analysis=basic --format=json
  <apk>` stdout. `<APK>` is the absolute input path the adapter compares against.
  This shape is the only one the capability-gated adapter accepts; any extra
  field, extra result, or mismatched artifactPath fails closed to `apkanalyzer`.

Refresh with the commands above when the minimum supported Android CLI version
moves. The tests in `android_tooling_test.go` pin the decode contract against
this shape.
