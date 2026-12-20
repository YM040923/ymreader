import io.github.keiyoushi.gradle.api.ContentWarning

plugins {
    alias(kei.plugins.extension)
}

keiyoushi {
    name = "折角"
    versionCode = 5
    contentWarning = ContentWarning.SAFE
    libVersion = "1.6"

    source {
        name = "折角"
        lang = "zh"
        baseUrl = "https://ymreader.invalid"
        id = 0x6E6F77656E7A6AL
    }
}
