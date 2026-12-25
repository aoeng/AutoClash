plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

val mobileBridge = file("libs/autoclash.aar")
val bridgeVariant = if (mobileBridge.isFile) "engine" else "noEngine"

android {
    namespace = "dev.autoclash.autoclash"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = flutter.ndkVersion

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        // TODO: Specify your own unique Application ID (https://developer.android.com/studio/build/application-id.html).
        applicationId = "dev.autoclash.autoclash"
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        minSdk = flutter.minSdkVersion
        targetSdk = flutter.targetSdkVersion
        // gradle.properties disables Flutter's ABI offsets for direct APK updates.
        versionCode = flutter.versionCode
        versionName = flutter.versionName
    }

    // Reduce standalone downloads. Android extracts these libraries on installation.
    packaging {
        jniLibs.useLegacyPackaging = true
    }

    buildTypes {
        release {
            // Release artifacts are signed offline, never with a developer debug key.
            signingConfig = null
            proguardFiles("proguard-rules.pro")
        }
    }
}

kotlin {
    sourceSets.named("main") {
        kotlin.srcDir("src/$bridgeVariant/kotlin")
    }
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

dependencies {
    implementation("androidx.core:core:1.15.0")
    if (mobileBridge.isFile) implementation(files(mobileBridge))
}

flutter {
    source = "../.."
}
