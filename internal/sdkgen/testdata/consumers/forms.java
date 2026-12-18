import forms.sdk.*;
import forms.sdk.Models.Input;
import java.util.List;
import java.util.Map;

public class Consumer {
    public static void main(String[] args) throws Exception {
        var client = new Client(System.getenv("SDK_URL"), "optional");
        var valid = new Input(Map.of(), List.of("abc"));
        for (long attempts : new long[]{1, 3, 8}) {
            try {
                client.forms().submit(valid, attempts);
                throw new AssertionError("Invalid attempts accepted");
            } catch (ValidationException expected) {}
        }
        try {
            client.forms().submit(new Input(Map.of(), List.of("123")), 4L);
            throw new AssertionError("Invalid array member accepted");
        } catch (ValidationException expected) {}
        client.forms().submit(valid, 4L);
    }
}
