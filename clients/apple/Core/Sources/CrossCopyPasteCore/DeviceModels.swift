import Foundation

/// Apple's name for an iPhone or iPad model ("iPhone 17 Pro Max"), from the
/// hardware code iOS gives every app ("iPhone18,2"): since iOS 16 an app
/// gets only "iPhone" as the device's name, so a new device is named by its
/// model instead. Every model that runs iOS or iPadOS 18, as Apple names them
/// on its "Identify your iPhone model" and "Identify your iPad model" pages,
/// made short for a device list: without the generation, and the inches as
/// " ("iPad Pro 12.9-inch (6th generation)" is iPad Pro 12.9"). A model
/// newer than this list has no name here, and stays "iPhone" or "iPad" until
/// it's added: each autumn's, and the spring's.
public enum DeviceModels {
    /// The model's name, or nil for a code this list doesn't have.
    public static func name(_ code: String) -> String? {
        names[code]
    }

    #if os(iOS)
    /// This iPhone or iPad's model name, if the list has it.
    public static var thisDevice: String? {
        name(code)
    }

    /// The hardware code: "iPhone18,2". In the Simulator, the simulated one's.
    static var code: String {
        if let simulated = ProcessInfo.processInfo.environment["SIMULATOR_MODEL_IDENTIFIER"] { return simulated }
        var info = utsname()
        uname(&info)
        return withUnsafeBytes(of: &info.machine) { bytes in
            String(decoding: bytes.prefix { $0 != 0 }, as: UTF8.self)
        }
    }
    #endif

    static let names: [String: String] = [
        "iPhone11,2": "iPhone XS",
        "iPhone11,4": "iPhone XS Max",
        "iPhone11,6": "iPhone XS Max",
        "iPhone11,8": "iPhone XR",
        "iPhone12,1": "iPhone 11",
        "iPhone12,3": "iPhone 11 Pro",
        "iPhone12,5": "iPhone 11 Pro Max",
        "iPhone12,8": "iPhone SE",
        "iPhone13,1": "iPhone 12 mini",
        "iPhone13,2": "iPhone 12",
        "iPhone13,3": "iPhone 12 Pro",
        "iPhone13,4": "iPhone 12 Pro Max",
        "iPhone14,2": "iPhone 13 Pro",
        "iPhone14,3": "iPhone 13 Pro Max",
        "iPhone14,4": "iPhone 13 mini",
        "iPhone14,5": "iPhone 13",
        "iPhone14,6": "iPhone SE",
        "iPhone14,7": "iPhone 14",
        "iPhone14,8": "iPhone 14 Plus",
        "iPhone15,2": "iPhone 14 Pro",
        "iPhone15,3": "iPhone 14 Pro Max",
        "iPhone15,4": "iPhone 15",
        "iPhone15,5": "iPhone 15 Plus",
        "iPhone16,1": "iPhone 15 Pro",
        "iPhone16,2": "iPhone 15 Pro Max",
        "iPhone17,1": "iPhone 16 Pro",
        "iPhone17,2": "iPhone 16 Pro Max",
        "iPhone17,3": "iPhone 16",
        "iPhone17,4": "iPhone 16 Plus",
        "iPhone17,5": "iPhone 16e",
        "iPhone18,1": "iPhone 17 Pro",
        "iPhone18,2": "iPhone 17 Pro Max",
        "iPhone18,3": "iPhone 17",
        "iPhone18,4": "iPhone Air",
        "iPhone18,5": "iPhone 17e",
        "iPhone19,2": "iPhone 18 Pro",
        "iPhone19,3": "iPhone 18 Pro Max",
        "iPhone19,4": "iPhone Duo",
        "iPhone19,7": "iPhone 18 Pro Max",
        "iPad7,11": "iPad",
        "iPad7,12": "iPad",
        "iPad8,1": "iPad Pro 11\"",
        "iPad8,2": "iPad Pro 11\"",
        "iPad8,3": "iPad Pro 11\"",
        "iPad8,4": "iPad Pro 11\"",
        "iPad8,5": "iPad Pro 12.9\"",
        "iPad8,6": "iPad Pro 12.9\"",
        "iPad8,7": "iPad Pro 12.9\"",
        "iPad8,8": "iPad Pro 12.9\"",
        "iPad8,9": "iPad Pro 11\"",
        "iPad8,10": "iPad Pro 11\"",
        "iPad8,11": "iPad Pro 12.9\"",
        "iPad8,12": "iPad Pro 12.9\"",
        "iPad11,1": "iPad mini",
        "iPad11,2": "iPad mini",
        "iPad11,3": "iPad Air",
        "iPad11,4": "iPad Air",
        "iPad11,6": "iPad",
        "iPad11,7": "iPad",
        "iPad12,1": "iPad",
        "iPad12,2": "iPad",
        "iPad13,1": "iPad Air",
        "iPad13,2": "iPad Air",
        "iPad13,4": "iPad Pro 11\"",
        "iPad13,5": "iPad Pro 11\"",
        "iPad13,6": "iPad Pro 11\"",
        "iPad13,7": "iPad Pro 11\"",
        "iPad13,8": "iPad Pro 12.9\"",
        "iPad13,9": "iPad Pro 12.9\"",
        "iPad13,10": "iPad Pro 12.9\"",
        "iPad13,11": "iPad Pro 12.9\"",
        "iPad13,16": "iPad Air",
        "iPad13,17": "iPad Air",
        "iPad13,18": "iPad",
        "iPad13,19": "iPad",
        "iPad14,1": "iPad mini",
        "iPad14,2": "iPad mini",
        "iPad14,3": "iPad Pro 11\"",
        "iPad14,4": "iPad Pro 11\"",
        "iPad14,5": "iPad Pro 12.9\"",
        "iPad14,6": "iPad Pro 12.9\"",
        "iPad14,8": "iPad Air 11\" (M2)",
        "iPad14,9": "iPad Air 11\" (M2)",
        "iPad14,10": "iPad Air 13\" (M2)",
        "iPad14,11": "iPad Air 13\" (M2)",
        "iPad15,3": "iPad Air 11\" (M3)",
        "iPad15,4": "iPad Air 11\" (M3)",
        "iPad15,5": "iPad Air 13\" (M3)",
        "iPad15,6": "iPad Air 13\" (M3)",
        "iPad15,7": "iPad (A16)",
        "iPad15,8": "iPad (A16)",
        "iPad16,1": "iPad mini (A17 Pro)",
        "iPad16,2": "iPad mini (A17 Pro)",
        "iPad16,3": "iPad Pro 11\" (M4)",
        "iPad16,4": "iPad Pro 11\" (M4)",
        "iPad16,5": "iPad Pro 13\" (M4)",
        "iPad16,6": "iPad Pro 13\" (M4)",
        "iPad16,8": "iPad Air 11\" (M4)",
        "iPad16,9": "iPad Air 11\" (M4)",
        "iPad16,10": "iPad Air 13\" (M4)",
        "iPad16,11": "iPad Air 13\" (M4)",
        "iPad17,1": "iPad Pro 11\" (M5)",
        "iPad17,2": "iPad Pro 11\" (M5)",
        "iPad17,3": "iPad Pro 13\" (M5)",
        "iPad17,4": "iPad Pro 13\" (M5)",
        "iPad19,1": "iPad mini (A20 Pro)",
        "iPad19,2": "iPad mini (A20 Pro)",
    ]
}
