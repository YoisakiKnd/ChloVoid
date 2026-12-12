import ActivityKit
import AppIntents
import SwiftUI
import WidgetKit

struct Entry: TimelineEntry { let date = Date() }
struct Provider: TimelineProvider {
    func placeholder(in context: Context) -> Entry { Entry() }
    func getSnapshot(in context: Context, completion: @escaping (Entry) -> Void) { completion(Entry()) }
    func getTimeline(in context: Context, completion: @escaping (Timeline<Entry>) -> Void) {
        completion(Timeline(entries: [Entry()], policy: .never))
    }
}

struct CaptureWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "Capture", provider: Provider()) { _ in
            Label("记一条", systemImage: "square.and.pencil")
                .widgetURL(URL(string: "chlovoid://capture"))
                .containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("快捷树洞")
        .supportedFamilies([.accessoryCircular, .accessoryRectangular, .systemSmall])
    }
}

@available(iOS 18.0, *)
struct CaptureControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        StaticControlConfiguration(kind: "com.chlovoid.capture") {
            ControlWidgetButton(action: CaptureIntent()) {
                Label("记一条", systemImage: "square.and.pencil")
            }
        }.displayName("记一条树洞")
    }
}

struct ProgressWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: Writing.self) { context in
            HStack {
                Label("写作 · \(context.state.count) 字", systemImage: "pencil.line")
                Spacer()
                Text(context.attributes.start, style: .timer).monospacedDigit()
            }.padding()
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.leading) { Text("\(context.state.count) 字") }
                DynamicIslandExpandedRegion(.trailing) { Text(context.attributes.start, style: .timer) }
            } compactLeading: {
                Image(systemName: "pencil.line")
            } compactTrailing: {
                Text("\(context.state.count)")
            } minimal: { Image(systemName: "pencil") }
        }
    }
}

@main
struct ChloWidgets: WidgetBundle {
    var body: some Widget {
        CaptureWidget()
        ProgressWidget()
        if #available(iOS 18.0, *) { CaptureControl() }
    }
}
