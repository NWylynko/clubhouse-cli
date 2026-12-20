type: fixed

`club sync` no longer sends game-engine and mobile build caches to your team: Godot's `.godot/`, Unity's `Library/`, `Temp/`, `Logs/`, `Obj/` and `UserSettings/`, Xcode's `DerivedData/` and `xcuserdata/`, CocoaPods' `Pods/`, Gradle's `.gradle/`, Flutter's `.dart_tool/` and Expo's `.expo/`. It skips them without changing your `.gitignore`.
