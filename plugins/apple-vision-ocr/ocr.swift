import Foundation
import ImageIO
import Vision

func fail(_ message: String, code: Int32 = 1) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(code)
}

guard CommandLine.arguments.count == 2 else {
    fail("usage: ocr <image-path>", code: 2)
}

let imageURL = URL(fileURLWithPath: CommandLine.arguments[1])
guard FileManager.default.isReadableFile(atPath: imageURL.path) else {
    fail("ocr: file not readable: \(imageURL.path)")
}

guard let source = CGImageSourceCreateWithURL(imageURL as CFURL, nil),
      CGImageSourceGetCount(source) > 0,
      CGImageSourceCreateImageAtIndex(source, 0, nil) != nil else {
    fail("ocr: not a supported image: \(imageURL.path)")
}

let request = VNRecognizeTextRequest()
request.recognitionLevel = .accurate
request.usesLanguageCorrection = true
if #available(macOS 13.0, *) {
    request.automaticallyDetectsLanguage = true
}

let handler = VNImageRequestHandler(url: imageURL, options: [:])
do {
    try handler.perform([request])
} catch {
    fail("ocr: vision request failed: \(error.localizedDescription)")
}

let observations = request.results ?? []
let lines = observations.compactMap { obs -> String? in
    let text = obs.topCandidates(1).first?.string.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return text.isEmpty ? nil : text
}

if !lines.isEmpty {
    print(lines.joined(separator: "\n"))
}
