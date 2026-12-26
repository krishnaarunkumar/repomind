from .base import Report


class HtmlReport(Report):
    def render(self):
        return "<p>" + super().render() + "</p>"


def build():
    report = HtmlReport()
    return report.run()
