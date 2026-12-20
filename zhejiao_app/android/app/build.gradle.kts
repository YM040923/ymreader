import java.util.Properties

plugins {
    id("com.android.application")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

val keystorePropertiesFile = rootProject.file("key.properties")
val keystoreProperties = Properties()
if (keystorePropertiesFile.isFile) {
    keystorePropertiesFile.inputStream().use { keystoreProperties.load(it) }
}
val releaseStore = keystoreProperties.getProperty("storeFile")
    ?.takeIf { it.isNotBlank() }?.let { file(it) }
val missingProperty = listOf("storeFile", "storePassword", "keyAlias", "keyPassword")
    .firstOrNull { keystoreProperties.getProperty(it).isNullOrBlank() }
val signingError = when {
    !keystorePropertiesFile.isFile -> "Configure android/key.properties for Next release signing."
    missingProperty != null -> "Missing release signing property: $missingProperty"
    releaseStore?.isFile != true -> "Release keystore file was not found."
    releaseStore?.name.equals("debug.keystore", ignoreCase = true) ||
        keystoreProperties.getProperty("keyAlias").trim().equals("AndroidDebugKey", ignoreCase = true) ->
        "Next releases require a private release key, not the Android debug key."
    else -> null
}

signingError?.let { message ->
    if (gradle.startParameter.taskNames.any { it.substringAfterLast(':').endsWith("Release", ignoreCase = true) }) {
        throw GradleException(message)
    }
    // Aggregate tasks such as assemble do not name the release variant directly.
    val checkSigning = tasks.register("checkNextReleaseSigning") {
        doLast { throw GradleException(message) }
    }
    tasks.configureEach {
        if (name in setOf("preReleaseBuild", "packageRelease", "packageReleaseBundle", "signReleaseBundle")) {
            dependsOn(checkSigning)
        }
    }
}

android {
    namespace = "com.nowen.reader.zhejiao"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = flutter.ndkVersion

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        applicationId = "com.nowen.reader.zhejiao"
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        minSdk = flutter.minSdkVersion
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
    }

    signingConfigs {
        create("release") {
            if (signingError == null) {
                storeFile = releaseStore
                storePassword = keystoreProperties.getProperty("storePassword")
                keyAlias = keystoreProperties.getProperty("keyAlias")
                keyPassword = keystoreProperties.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.getByName("release")
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}
