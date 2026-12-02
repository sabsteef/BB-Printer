// Draws the PrintBridge app icon (original artwork) to a 1024x1024 PNG.
// Usage: swift ios/tools/make-app-icon.swift <output.png>
import AppKit

let size: CGFloat = 1024
let out = CommandLine.arguments.dropFirst().first ?? "AppIcon.png"

func rgb(_ hex: UInt32) -> CGColor {
    CGColor(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
}

let space = CGColorSpace(name: CGColorSpace.sRGB)!
let ctx = CGContext(data: nil, width: Int(size), height: Int(size), bitsPerComponent: 8, bytesPerRow: 0,
                    space: space, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
// Flip so y grows downwards, like the drawing below assumes.
ctx.translateBy(x: 0, y: size)
ctx.scaleBy(x: 1, y: -1)

// Background: graphite gradient (iOS applies the rounded mask itself).
let bg = CGGradient(colorsSpace: space, colors: [rgb(0x2A3038), rgb(0x12161A)] as CFArray, locations: [0, 1])!
ctx.drawLinearGradient(bg, start: CGPoint(x: 0, y: 0), end: CGPoint(x: 0, y: size), options: [])

let frameColor = rgb(0xE8ECEF)
let accentTop = rgb(0x2DD4BF)
let accentBottom = rgb(0x0E9384)

// Printer frame: open box with a gantry bar.
let frame = CGRect(x: 200, y: 190, width: 624, height: 650)
ctx.setStrokeColor(frameColor)
ctx.setLineWidth(46)
ctx.setLineJoin(.round)
ctx.addPath(CGPath(roundedRect: frame, cornerWidth: 70, cornerHeight: 70, transform: nil))
ctx.strokePath()

// Gantry and print head.
ctx.setLineCap(.round)
ctx.setLineWidth(30)
ctx.move(to: CGPoint(x: 250, y: 330))
ctx.addLine(to: CGPoint(x: 774, y: 330))
ctx.strokePath()
let head = CGRect(x: 432, y: 280, width: 160, height: 110)
ctx.setFillColor(frameColor)
ctx.addPath(CGPath(roundedRect: head, cornerWidth: 26, cornerHeight: 26, transform: nil))
ctx.fillPath()
// Nozzle.
ctx.setFillColor(accentTop)
ctx.move(to: CGPoint(x: 472, y: 390))
ctx.addLine(to: CGPoint(x: 552, y: 390))
ctx.addLine(to: CGPoint(x: 512, y: 450))
ctx.closePath()
ctx.fillPath()

// Printed object: stacked layers, narrowing to the top, in the accent gradient.
let layers: [(CGFloat, CGFloat)] = [(330, 711), (360, 655), (390, 599), (420, 543)] // (width, y); bottom layer rests on the bed
for (i, (w, y)) in layers.enumerated() {
    let t = CGFloat(i) / CGFloat(layers.count - 1)
    let c = accentBottom.components!, d = accentTop.components!
    let mix = CGColor(srgbRed: c[0] + (d[0] - c[0]) * t, green: c[1] + (d[1] - c[1]) * t,
                      blue: c[2] + (d[2] - c[2]) * t, alpha: 1)
    let width = w - CGFloat(i) * 60 - 70
    let rect = CGRect(x: (size - width) / 2, y: y, width: width, height: 46)
    ctx.setFillColor(mix)
    ctx.addPath(CGPath(roundedRect: rect, cornerWidth: 23, cornerHeight: 23, transform: nil))
    ctx.fillPath()
}

// Bed.
ctx.setStrokeColor(frameColor)
ctx.setLineWidth(30)
ctx.move(to: CGPoint(x: 300, y: 772))
ctx.addLine(to: CGPoint(x: 724, y: 772))
ctx.strokePath()

let image = ctx.makeImage()!
let rep = NSBitmapImageRep(cgImage: image)
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: out))
print("wrote \(out)")
